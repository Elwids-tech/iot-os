package entities

import (
	"context"
	"net/http"
	"slices"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// Groupings across the tree (spec 009, FR-023): `Feeder12` is a member of
// `EastDivision` while staying where it is. One current membership per member and group
// type, so joining a second division ends the first (the PHP application's
// MembershipController and Memberships).

func init() {
	access.Bind(access.Binding{Parameter: "group", After: "memberships", Table: "entities", Class: entityClass, Organization: "organization_id"})
}

// membershipRow is a membership with the entity on its other side.
type membershipRow struct {
	ID        int64      `db:"id"`
	UUID      string     `db:"uuid"`
	Name      string     `db:"name"`
	Path      string     `db:"path"`
	TypeKey   string     `db:"type_key"`
	StartedAt *time.Time `db:"started_at"`
	EndedAt   *time.Time `db:"ended_at"`
	EndReason *string    `db:"end_reason"`
}

func entityRef(uuid, name, path, typeKey string) *php.Object {
	ref := php.NewObject()
	ref.Set("uuid", uuid)
	ref.Set("name", name)
	ref.Set("path", path)
	ref.Set("type_key", typeKey)

	return ref
}

// MembershipIndex answers `GET .../entities/{entity}/memberships` (`membership.index`):
// the groups the entity belongs to and the members it holds, current first, with
// history.
func MembershipIndex(r *web.Request) *web.Response {
	entity, answer := boundEntity(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(r.Context(), PermissionView); refused != nil {
		return refused
	}
	side := func(side, other, key string) (php.List, error) {
		rows, err := db.Select[membershipRow](r.Context(), `select m.id, o.uuid::text as uuid, o.name, o.path, t.key as type_key, m.started_at, m.ended_at, m.end_reason
			from public.entity_memberships m
			join public.entities o on o.id = m.`+other+`_id
			join public.entity_types t on t.id = o.entity_type_id
			where m.`+side+`_id = ?
			order by m.ended_at is not null, m.started_at desc, m.id desc`, entity.ID)
		if err != nil {
			return nil, err
		}
		list := php.List{}
		for _, row := range rows {
			item := php.NewObject()
			item.Set(key, entityRef(row.UUID, row.Name, row.Path, row.TypeKey))
			item.Set("started_at", iso(row.StartedAt))
			item.Set("ended_at", iso(row.EndedAt))
			item.Set("end_reason", textOf(row.EndReason))
			list = append(list, item)
		}

		return list, nil
	}
	groups, err := side("member", "group", "group")
	if err != nil {
		return web.Fail(err)
	}
	members, err := side("group", "member", "member")
	if err != nil {
		return web.Fail(err)
	}
	data := php.NewObject()
	data.Set("groups", groups)
	data.Set("members", members)

	return runtime.JSON(dataOf(data))
}

// MembershipStore answers `POST .../entities/{entity}/memberships` (`membership.store`):
// the entity joins a group. A current membership in another group of the same type
// ends, so a feeder is in one division at a time.
func MembershipStore(r *web.Request) *web.Response {
	ctx := r.Context()
	bound, answer := boundEntity(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(ctx, PermissionManage); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"group_uuid", "required|uuid"}}); invalid.Any() {
		return invalid.Response()
	}
	given, _ := fields.Get("group_uuid")
	named, err := entityWhere(ctx, `e.organization_id = ? and e.uuid = ?`, bound.OrganizationID, rules.String(given))
	if err != nil {
		return web.Fail(err)
	}
	if named == nil {
		return api.Refused("group_uuid", "Choose a group in this organization.")
	}

	var group *branch
	var startedAt *time.Time
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if err := lockTree(ctx, bound.OrganizationID); err != nil {
			return err
		}
		member, err := freshEntity(ctx, bound.ID)
		if err != nil {
			return err
		}
		if group, err = freshEntity(ctx, named.ID); err != nil {
			return err
		}
		switch {
		case group.OrganizationID != member.OrganizationID:
			return refused("group_uuid", "Choose a group in this organization.")
		case member.ArchivedAt != nil || group.ArchivedAt != nil:
			return refused("group_uuid", "Archived entities cannot join or hold members.")
		case member.ID == group.ID:
			return refused("group_uuid", "An entity cannot be a member of itself.")
		}
		contains := func(outer, inner *branch) (bool, error) {
			return exists(ctx, `select 1 from public.entity_closure where ancestor_id = ? and descendant_id = ?`, outer.ID, inner.ID)
		}
		memberHolds, err := contains(member, group)
		if err != nil {
			return err
		}
		groupHolds, err := contains(group, member)
		if err != nil {
			return err
		}
		if memberHolds || groupHolds {
			outer, inner := group, member
			if memberHolds {
				outer, inner = member, group
			}

			return refused("group_uuid", inner.Name+" is inside "+outer.Name+": the tree already relates them.")
		}
		if !slices.Contains(group.t.Members(), member.t.Key) {
			return refused("group_uuid", "A "+group.t.Name+" cannot hold a "+member.t.Name+" as a member.")
		}

		type current struct {
			ID        int64      `db:"id"`
			GroupID   int64      `db:"group_id"`
			StartedAt *time.Time `db:"started_at"`
		}
		open, err := db.Select[current](ctx, `select id, group_id, started_at from public.entity_memberships
			where member_id = ? and group_type_id = ? and ended_at is null limit 1 for update`, member.ID, group.TypeID)
		if err != nil {
			return err
		}
		if len(open) > 0 && open[0].GroupID == group.ID {
			startedAt = open[0].StartedAt

			return nil
		}
		at := now(ctx)
		if len(open) > 0 {
			if err := closeMembership(ctx, open[0].ID, member.Entity, "replaced", at); err != nil {
				return err
			}
		}
		actor := access.In(ctx).User.ID
		if _, err := db.Exec(ctx, `insert into public.entity_memberships (organization_id, member_id, group_id, group_type_id, started_at, started_by)
			values (?, ?, ?, ?, ?, ?)`, member.OrganizationID, member.ID, group.ID, group.TypeID, storedTime(at), actor); err != nil {
			return err
		}
		startedAt = &at

		return logEntity(ctx, "entity.membership_started", member.Entity, map[string]any{"member": member.Path, "group": group.Path}, nil, nil)
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}
	data := php.NewObject()
	data.Set("group", entityRef(group.UUID, group.Name, group.Path, group.t.Key))
	data.Set("started_at", iso(startedAt))

	return runtime.JSON(dataOf(data))
}

// MembershipDestroy answers `DELETE .../entities/{entity}/memberships/{group}`
// (`membership.destroy`): the entity's current membership in that group ends.
func MembershipDestroy(r *web.Request) *web.Response {
	ctx := r.Context()
	bound, answer := boundEntity(r)
	if answer != nil {
		return answer
	}
	if refused := access.Authorize(ctx, PermissionManage); refused != nil {
		return refused
	}
	group := access.In(ctx).BoundAt("group")
	if group.OrganizationID != bound.OrganizationID {
		return api.Message(http.StatusNotFound, "")
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := lockTree(ctx, bound.OrganizationID); err != nil {
			return err
		}
		open, err := db.Select[int64](ctx, `select id from public.entity_memberships
			where member_id = ? and group_id = ? and ended_at is null limit 1 for update`, bound.ID, group.ID)
		if err != nil || len(open) == 0 {
			return err
		}

		return closeMembership(ctx, open[0], bound, "left", now(ctx))
	})
	if err != nil {
		return web.Fail(err)
	}

	return &web.Response{Status: http.StatusNoContent}
}

// closeMembership is Memberships::close: the membership ends for a reason, and the
// member's history says so.
func closeMembership(ctx context.Context, id int64, member *Entity, reason string, at time.Time) error {
	if _, err := db.Exec(ctx, `update public.entity_memberships set ended_at = ?, end_reason = ?, ended_by = ? where id = ?`,
		storedTime(at), reason, access.In(ctx).User.ID, id); err != nil {
		return err
	}
	group, err := db.Select[string](ctx, `select g.path from public.entity_memberships m join public.entities g on g.id = m.group_id where m.id = ?`, id)
	if err != nil {
		return err
	}

	return logEntity(ctx, "entity.membership_ended", member, map[string]any{"member": member.Path, "group": group[0], "reason": reason}, nil, nil)
}

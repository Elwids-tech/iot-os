package profiles

import (
	"context"
	"strconv"

	"go.laravel.com/db"
)

// Profile versions copied to another organization of the billing account when devices
// move there (spec 031, research R5): the PHP application's ProfileCopier, as far as a
// move's review reads it. Copying itself is the move's cutover.

// CopySource is a profile version a move would copy: the artifact, its profile, and the
// codes the copy would start from (the definition's, else the profile's).
type CopySource struct {
	ArtifactID, ProfileID int64
	// DefinitionCode is the definition's `profile.code`, when it has one.
	DefinitionCode *string
	ProfileCode    string
}

// CopyCode is ProfileCopier::codeFor: the code the copy has, or will have, in the
// target; it writes nothing. A version already copied keeps its copy's code; another
// version of a copied profile goes to the profile copied before, unless that one is
// archived; anything else takes the source's code, or `<code>-2`, `-3`… when the target
// uses it (deleted profiles still hold their code).
func CopyCode(ctx context.Context, source CopySource, target int64) (string, error) {
	codes, err := db.Select[*string](ctx, `
		select (select profile.code from public.device_profiles profile where profile.id = copy.target_profile_id)
		  from public.device_profile_copies copy
		 where copy.source_artifact_id = ? and copy.target_organization_id = ? limit 1`, source.ArtifactID, target)
	if err != nil {
		return "", err
	}
	if len(codes) == 0 {
		codes, err = db.Select[*string](ctx, `
			select profile.code from public.device_profiles profile
			 where profile.id = (select copy.target_profile_id from public.device_profile_copies copy
			                      where copy.source_profile_id = ? and copy.target_organization_id = ? order by copy.id desc limit 1)
			   and profile.deleted_at is null and profile.status <> 'archived'`, source.ProfileID, target)
		if err != nil {
			return "", err
		}
	}
	if len(codes) > 0 && codes[0] != nil {
		return *codes[0], nil
	}
	code := source.ProfileCode
	if source.DefinitionCode != nil {
		code = *source.DefinitionCode
	}
	candidate := code
	for suffix := 2; ; suffix++ {
		taken, err := db.Select[int](ctx, `select 1 from public.device_profiles where organization_id = ? and code = ? limit 1`, target, candidate)
		if err != nil {
			return "", err
		}
		if len(taken) == 0 {
			return candidate, nil
		}
		candidate = code + "-" + strconv.Itoa(suffix)
	}
}

// Copied is ProfileCopier::copied: whether this version already has a copy in the
// target.
func Copied(ctx context.Context, artifact, target int64) (bool, error) {
	found, err := db.Select[int](ctx, `select 1 from public.device_profile_copies where source_artifact_id = ? and target_organization_id = ? limit 1`, artifact, target)

	return len(found) > 0, err
}

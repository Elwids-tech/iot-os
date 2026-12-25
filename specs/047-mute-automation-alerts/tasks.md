# Tasks: Mute an Automation's Alert

**Input**: [spec.md](spec.md), [plan.md](plan.md)

One pull request, in this order.

## Foundation

- [x] T001 Add the mute columns in a migration in `apps/api-go/database/platform/`
- [x] T002 Describe `alert-mute` and `alert_mute` in `contracts/openapi/openapi.json`

## User Story 1 - Mute the alert from its node (P1)

- [x] T003 [US1] Add the handler, route, audit entries and views in `apps/api-go/domain/devices/alertmute.go`, `workflows.go` and `dagreads.go`
- [x] T004 [US1] Stop a muted alert's notifications in `apps/api-go/domain/devices/runtimeworkflows.go` and `alertdelivery.go`
- [x] T005 [P] [US1] Test the operation's statuses, both channels, the bell and a waiting delivery in `apps/api-go/tests/feature/`
- [x] T006 [US1] Add `extras` (a control and a note on a node's card) to `packages/workflow-editor/src/index.tsx`
- [x] T007 [US1] Add the node's bell and menu in `apps/portal/src/automation/AlertMute.tsx` and show a mute in the automations list

## User Story 2 - Hear about it again (P1)

- [x] T008 [US2] Test a mute that ends, unmuting, and no recovery notice for an alert raised muted, in `apps/api-go/tests/feature/`

## Polish

- [x] T009 [P] Update `docs/features/alerts.md`, `docs/features/automation.md` and the in-product help
- [x] T010 End-to-end test in `apps/portal/e2e/`, with an accessibility check
- [x] T011 Check in the running stack: a real alert muted, its command still sent, in both themes

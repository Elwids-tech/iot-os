# Tasks: Mute an Automation's Alert

**Input**: [spec.md](spec.md), [plan.md](plan.md)

One pull request, in this order.

## Foundation

- [ ] T001 Add the mute columns in a migration in `apps/api-go/database/platform/`
- [ ] T002 Describe `alert-mute` and `alert_mute` in `contracts/openapi/openapi.json`

## User Story 1 - Mute the alert from its node (P1)

- [ ] T003 [US1] Add the handler, route, audit entries and views in `apps/api-go/domain/devices/alertmute.go`, `workflows.go` and `dagreads.go`
- [ ] T004 [US1] Stop a muted alert's notifications in `apps/api-go/domain/devices/runtimeworkflows.go` and `alertdelivery.go`
- [ ] T005 [P] [US1] Test the operation's statuses, both channels, the bell and a waiting delivery in `apps/api-go/tests/feature/`
- [ ] T006 [US1] Add `renderNodeAction` to `packages/workflow-editor/src/index.tsx`
- [ ] T007 [US1] Add the node's bell and menu in `apps/portal/src/automation/AlertMute.tsx` and show a mute in the automations list

## User Story 2 - Hear about it again (P1)

- [ ] T008 [US2] Test a mute that ends, unmuting, and no recovery notice for an alert raised muted, in `apps/api-go/tests/feature/`

## Polish

- [ ] T009 [P] Update `docs/features/alerts.md`, `docs/features/automation.md` and the in-product help
- [ ] T010 End-to-end test in `apps/portal/e2e/`, with an accessibility check
- [ ] T011 Check in the running stack: a real alert muted, its command still sent, in both themes

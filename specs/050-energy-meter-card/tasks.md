# Tasks: Energy Meter Card

**Input**: [spec.md](spec.md), [plan.md](plan.md)

One pull request, in this order.

- [x] T001 [US3] Marks (total, group) and their checks in `apps/api-go/domain/profiles/`
- [x] T002 [US1] Panel settings and their checks in `apps/api-go/domain/dashboards/presets.go`
- [x] T003 [US2] Suggestions and size in Go and the portal, pinned in `contracts/dashboards/v1/panel-suggestions.fixture.json`
- [x] T004 [US2] The assistant's panel settings in `apps/api-go/domain/assistant/dashboardpanels.go`
- [x] T005 [US1] What the card says in `apps/portal/src/dashboards/presets.ts`, `presetCard.ts` and `compare.ts`, with a test for each state
- [x] T006 [US1] The rows card in `packages/ui/src/components/rows-card.tsx`, with a story for each state
- [x] T007 [US4] Rows with names and bars in `apps/portal/src/dashboards/RowsPanel.tsx`
- [x] T008 [US2] [US3] The panel picker, panel editor and the profile's Stands for field
- [x] T009 End-to-end tests with accessibility checks in `apps/portal/e2e/energy-meter.spec.ts`
- [x] T010 Docs, ADR and in-product help
- [ ] T011 Check with a real meter in the running stack, once a profile is marked and activated

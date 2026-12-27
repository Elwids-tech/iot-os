package feature_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"app/tests"
)

// directDispatches are the functions that may queue a job with package queue, and why. A
// job pushed that way is lost when the push fails or the process stops after the commit,
// so one that a stored row waits for is queued with support/outbox instead, in the
// transaction that writes the row.
var directDispatches = map[string]string{
	"support/outbox/outbox.go Dispatch": "The outbox itself: outside a transaction, or on a queue that is not the database's.",

	"domain/devices/bulk.go onboardChunk":               "The next pass of a run, queued by the pass before it: a push that fails, or a stop, fails that job, and Failed closes the run.",
	"domain/devices/profilemigrations.go pass":          "The next pass of a run, queued by the pass before it: a push that fails, or a stop, fails that job, and Failed closes the run.",
	"domain/assistant/messages.go queueRun":             "assistant:recover closes a reply no worker took, every minute.",
	"domain/billing/scheduled.go PaymentReminders":      "No row waits for the charge: the next day's run finds none made and queues it again.",
	"domain/adapters/activation.go ActivateCandidates":  "No row waits for the batch, only its progress in the cache: the sources stay as they were and can be activated again.",
	"domain/adapters/webhooksecrets.go synced":          "The request answers that the receiver did not confirm the change; the next change or deployment tells it too.",
	"domain/adapters/adapterwrites.go syncLater":        "The receiver is told again by the next save or deployment.",
	"domain/adapters/connectionwrite.go redeployWrites": "The data source runs on with its earlier sign-in until its next deployment.",
}

// dispatching are the functions of package queue that queue a job or start a dispatch.
var dispatching = []string{"Dispatch", "Bulk", "Delay", "DelayUntil", "OnConnection", "OnQueue", "OnGroup", "DeduplicationID", "PendingDispatch", "NewChain", "NewBatch"}

func Test_jobs_dispatched_without_the_outbox_are_known(t *testing.T) {
	root := filepath.Join(tests.Root(), "apps", "api-go")
	found := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, _ := filepath.Rel(root, path)
		if entry.IsDir() && (name == "tests" || name == "storage") {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for _, declared := range file.Decls {
			within := "a variable"
			if function, is := declared.(*ast.FuncDecl); is {
				within = function.Name.Name
			}
			ast.Inspect(declared, func(node ast.Node) bool {
				if used, is := node.(*ast.SelectorExpr); is && slices.Contains(dispatching, used.Sel.Name) {
					if from, is := used.X.(*ast.Ident); is && from.Name == "queue" {
						found[filepath.ToSlash(name)+" "+within] = true
					}
				}

				return true
			})
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for place := range found {
		if directDispatches[place] == "" {
			t.Errorf("%s dispatches a job with package queue. Use support/outbox in the transaction that needs the job, or list it here with what happens when the job is lost.", place)
		}
	}
	for place := range directDispatches {
		if !found[place] {
			t.Errorf("%s no longer dispatches a job with package queue: remove it from the list", place)
		}
	}
}

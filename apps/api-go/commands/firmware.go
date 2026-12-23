package commands

import (
	"context"
	"flag"

	"go.laravel.com/console"

	"app/domain/firmware"
)

// StarterFixtures is `firmware:starter-fixtures`: firmware starters built from the
// contract fixtures, with no database, for CI to compile and for the golden outputs.
type StarterFixtures struct {
	output   string
	revision int64
	golden   bool
}

func (*StarterFixtures) Name() string { return "firmware:starter-fixtures" }
func (*StarterFixtures) Description() string {
	return "Build firmware starters from the contract fixtures, for CI and the golden outputs."
}

func (s *StarterFixtures) Flags(flags *flag.FlagSet) {
	flags.StringVar(&s.output, "output", "", "Write every starter to `folder`/<target>/<starter>/")
	flags.Int64Var(&s.revision, "revision", 0, "Use profile revisions up to this one")
	flags.BoolVar(&s.golden, "golden", false, "Rewrite contracts/firmware/fixtures/expected/")
}

func (s *StarterFixtures) Run(ctx context.Context, c *console.Console) error {
	if s.output == "" && !s.golden {
		return refuse(c, "Pass --output=<folder>, --golden or both.")
	}
	fixtures := firmware.FixturesFrom(ctx)
	if s.output != "" {
		fixtures.Revision = s.revision
		written, err := fixtures.Write(s.output)
		if err != nil {
			return err
		}
		for _, folder := range written {
			c.Line(folder)
		}
	}
	if s.golden {
		// The golden outputs are of the newest revisions, whatever --revision says.
		fixtures.Revision = 0
		expected, err := fixtures.WriteGolden()
		if err != nil {
			return err
		}
		c.Line(expected)
	}

	return nil
}

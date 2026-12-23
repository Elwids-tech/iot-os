package template

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

// What the PHP application answered, frozen when it was removed (ADR-065): the schemas `public`, `api_go` and
// `api_go_test` as pg_dump writes them, compressed. It holds the PHP migrations' tables,
// the permission rows, the recorder's cast and every recorded answer. It was taken before
// the runtime's migrations, so it holds no hypertable and loads into any server.
//
// Nothing writes it again. An answer that is meant to change is changed by a file in
// changes/, and new behaviour is tested by a test that says what it expects.
const frozenFile = "frozen.sql.gz"

func frozenPath() string {
	return filepath.Join(Root(), "apps", "api-go", "tests", "template", frozenFile)
}

// extensions are what the schema needs; a dump of chosen schemas leaves them out.
var extensions = []string{"pg_trgm"}

// Change runs the files of changes/, in the order of their names: each is SQL that changes
// recorded answers, beside the change to the application it belongs to (changes/README.md).
func Change(ctx context.Context, conn *pgx.Conn) error {
	files, err := filepath.Glob(filepath.Join(Root(), "apps", "api-go", "tests", "template", "changes", "*.sql"))
	if err != nil {
		return err
	}
	for _, file := range files {
		sql, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if _, err := conn.PgConn().Exec(ctx, string(sql)).ReadAll(); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(file), err)
		}
	}

	return nil
}

// copyIn is the statement a table's rows follow in a dump.
var copyIn = regexp.MustCompile(`^COPY .* FROM stdin;$`)

// Load puts the frozen file in the empty database conn is connected to. It reads the dump
// itself, so nobody needs psql: statements between two tables' rows go to the server
// together, and rows go through COPY.
func Load(ctx context.Context, conn *pgx.Conn) error {
	file, err := os.Open(frozenPath())
	if err != nil {
		return err
	}
	defer file.Close()
	content, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	for _, extension := range extensions {
		if _, err := conn.Exec(ctx, "create extension if not exists "+extension+" with schema public"); err != nil {
			return err
		}
	}

	return load(ctx, conn, bufio.NewReader(content))
}

func load(ctx context.Context, conn *pgx.Conn, dump *bufio.Reader) error {
	var statements strings.Builder
	send := func() error {
		sql := statements.String()
		statements.Reset()
		_, err := conn.PgConn().Exec(ctx, sql).ReadAll()

		return err
	}
	for {
		line, err := dump.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		ended := err != nil
		statement := strings.TrimSuffix(line, "\n")
		switch {
		// psql's own commands (\restrict), and the schema every new database has.
		case strings.HasPrefix(statement, `\`), statement == "CREATE SCHEMA public;":
		case copyIn.MatchString(statement):
			if err := send(); err != nil {
				return err
			}
			if _, err := conn.PgConn().CopyFrom(ctx, &rows{dump: dump}, statement); err != nil {
				return fmt.Errorf("%s: %w", statement, err)
			}
		default:
			statements.WriteString(line)
		}
		if ended {
			return send()
		}
	}
}

// rows reads one table's rows from a dump, up to the line that ends them.
type rows struct {
	dump *bufio.Reader
	line []byte
	done bool
}

func (r *rows) Read(into []byte) (int, error) {
	if len(r.line) == 0 {
		if r.done {
			return 0, io.EOF
		}
		line, err := r.dump.ReadBytes('\n')
		if err != nil {
			return 0, fmt.Errorf("the dump ends inside a table's rows: %w", err)
		}
		if string(line) == "\\.\n" {
			r.done = true

			return 0, io.EOF
		}
		r.line = line
	}
	read := copy(into, r.line)
	r.line = r.line[read:]

	return read, nil
}

package feature_test

import (
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"app/domain/assistant"
	"app/tests"
)

// The worker's profile and device onboarding replies, against what the PHP worker did
// with the same conversations before it was deleted (testdata/kept_replies.json.gz):
// every request to the provider and the adapter manager, with the instructions, the
// remembered conversation and each tool's result in it, and what the replies left in the
// database.
//
// Ids and times made while answering differ, so each is written as `<uuid:n>` in the
// order they first appear, and `<now>`; a provider's name on a remembered message, which
// covers its address, is written the same way. Ids the fixtures give begin with `a6c0ffee-`.
//
// The text streamed by a reply that stopped is not compared: it is written every quarter
// of a second, so how much was written depends on the clock. The kept answer is.

// repliesRecording is what PHP was given and did.
type repliesRecording struct {
	// Files are the uploaded files by their path on the local disk, in base64.
	Files map[string]string
	Setup string
	Steps []repliesStep
	// Texts are the long texts of the requests, which name one as `@text:n`.
	Texts   []string
	Effects struct {
		SQL    string
		Result json.RawMessage
	}
}

// repliesStep is SQL run between replies, or a reply the worker writes.
type repliesStep struct {
	Name, SQL, Run, Status string
	Exchanges              []repliesExchange
}

// repliesExchange is one request PHP made and the answer it was given.
type repliesExchange struct {
	Asked struct {
		Method, Path string
		Headers      map[string]string
		Body         any
	}
	Answer struct {
		Status     int
		Type, Body string
		// During is SQL run while the request is answered, such as the reply's cancellation.
		During string
	}
}

// repliesTold is the note on marks that the profile knowledge gained after the
// recording (spec 050); every recorded request that carries the notes gets it in its place.
const repliesTold = "display_config.role total marks a number as the figure of the whole device, and display_config.group, such as L1, as one of a group like a phase, a zone or a pump; never both. Ready-made dashboard cards find their readings by these marks and the unit: for an energy meter, mark the energy counter as total and give each phase's current and voltage (phase to neutral) that phase's group. Mark only what the documentation or the person says; never guess from a name."

var repliesUntold = regexp.MustCompile(`(\\*",\\*")(Publication, bindings, live controls)`)

func repliesRead(t *testing.T) *repliesRecording {
	t.Helper()
	file, err := os.Open(filepath.Join("testdata", "kept_replies.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unzipped, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	text, err := io.ReadAll(unzipped)
	if err != nil {
		t.Fatal(err)
	}
	text = repliesUntold.ReplaceAll(text, []byte("${1}"+repliesTold+"${1}${2}"))
	var recording repliesRecording
	if err := json.Unmarshal(text, &recording); err != nil {
		t.Fatal(err)
	}

	return &recording
}

var (
	repliesUUID     = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	repliesMoment   = regexp.MustCompile(`20\d\d-\d\d-\d\d[T ]\d\d:\d\d:\d\d(\.\d+)?(Z|\+00:00)?`)
	repliesProvider = regexp.MustCompile(`ondemand_[0-9a-f]{32}`)
	repliesDisk     = regexp.MustCompile(`"[^"]*?assistant(\\*/)a6c0ffee`)
)

// repliesRecorded is the time the test's clock starts at, which the fixtures' times follow.
var repliesRecorded time.Time

// repliesNames gives what was made while answering the names the recording has for it.
type repliesNames map[string]int

func (n repliesNames) of(text string) string {
	named := func(kind string) func(id string) string {
		return func(id string) string {
			if strings.HasPrefix(id, "a6c0ffee-") {
				return id
			}
			if n[id] == 0 {
				n[id] = len(n) + 1
			}

			return "<" + kind + ":" + strconv.Itoa(n[id]) + ">"
		}
	}
	text = repliesUUID.ReplaceAllStringFunc(text, named("uuid"))
	text = repliesProvider.ReplaceAllStringFunc(text, named("provider"))
	text = repliesDisk.ReplaceAllString(text, `"<disk>assistant${1}a6c0ffee`)

	return repliesMoment.ReplaceAllStringFunc(text, func(moment string) string {
		at, err := time.Parse("2006-01-02T15:04:05", strings.Replace(moment[:19], " ", "T", 1))
		if err == nil && (at.Sub(repliesRecorded).Abs() < 25*time.Hour || time.Since(at).Abs() < 25*time.Hour) {
			return "<now>"
		}

		return moment
	})
}

// repliesDifference is where two decoded documents first differ, or nothing.
func repliesDifference(at string, got, want any) string {
	switch want := want.(type) {
	case map[string]any:
		if got, isObject := got.(map[string]any); isObject {
			keys := []string{}
			for key := range want {
				keys = append(keys, key)
			}
			for key := range got {
				if _, has := want[key]; !has {
					keys = append(keys, key)
				}
			}
			slices.Sort(keys)
			for _, key := range keys {
				mine, has := got[key]
				theirs, wanted := want[key]
				if has != wanted {
					return fmt.Sprintf("%s.%s: here %v, in PHP %v", at, key, has, wanted)
				}
				if found := repliesDifference(at+"."+key, mine, theirs); found != "" {
					return found
				}
			}

			return ""
		}
	case []any:
		if got, isList := got.([]any); isList {
			for i := range min(len(got), len(want)) {
				if found := repliesDifference(at+"."+strconv.Itoa(i), got[i], want[i]); found != "" {
					return found
				}
			}
			if len(got) != len(want) {
				return fmt.Sprintf("%s: %d here, %d in PHP", at, len(got), len(want))
			}

			return ""
		}
	case string:
		if got, isText := got.(string); isText && got != want {
			i := 0
			for i < min(len(got), len(want)) && got[i] == want[i] {
				i++
			}
			around := func(text string) string { return text[max(0, i-120):min(len(text), i+240)] }

			return fmt.Sprintf("%s at %d:\nhere:   %q\nin PHP: %q", at, i, around(got), around(want))
		}
	}
	if !reflect.DeepEqual(got, want) {
		return fmt.Sprintf("%s: here %v, in PHP %v", at, got, want)
	}

	return ""
}

func (r *repliesRecording) whole(value any) any {
	switch value := value.(type) {
	case string:
		if at, isText := strings.CutPrefix(value, "@text:"); isText {
			i, _ := strconv.Atoi(at)

			return r.Texts[i]
		}
	case map[string]any:
		for key := range value {
			value[key] = r.whole(value[key])
		}
	case []any:
		for i := range value {
			value[i] = r.whole(value[i])
		}
	}

	return value
}

// repliesServer is the provider and the adapter manager, which expect what PHP asked.
type repliesServer struct {
	t         *testing.T
	client    *laraveltest.Client
	recording *repliesRecording
	names     repliesNames
	step      *repliesStep
	asked     int
	// instead answers a test that is not in the recording.
	instead http.HandlerFunc
}

func (s *repliesServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.instead != nil {
		s.instead(w, r)

		return
	}
	body, _ := io.ReadAll(r.Body)
	s.asked++
	// The other organization's rows all have its name in theirs.
	if strings.Contains(string(body), "Harbour") {
		s.t.Errorf("%s request %d has another organization's data", s.step.Name, s.asked)
	}
	if s.asked > len(s.step.Exchanges) {
		s.t.Errorf("%s: asked %s, which PHP did not", s.step.Name, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)

		return
	}
	exchange := s.step.Exchanges[s.asked-1]
	where := s.step.Name + " request " + strconv.Itoa(s.asked)
	if r.Method != exchange.Asked.Method || r.URL.Path != exchange.Asked.Path {
		s.t.Errorf("%s: asked %s %s, PHP asked %s %s", where, r.Method, r.URL.Path, exchange.Asked.Method, exchange.Asked.Path)
	}
	for name, value := range exchange.Asked.Headers {
		if r.Header.Get(name) != value {
			s.t.Errorf("%s: header %s is %q, in PHP %q", where, name, r.Header.Get(name), value)
		}
	}
	var got any
	if err := json.Unmarshal([]byte(s.names.of(string(body))), &got); err != nil {
		s.t.Errorf("%s: %v", where, err)
	}
	got = tests.WithoutCacheMarks(s.t, got)
	if found := repliesDifference("body", got, s.recording.whole(exchange.Asked.Body)); found != "" {
		s.t.Errorf("%s: %s", where, found)
	}
	answer := s.filled(exchange.Answer.Body)
	if exchange.Answer.During != "" {
		exec(s.t, s.client, exchange.Answer.During)
	}
	w.Header().Set("Content-Type", exchange.Answer.Type)
	w.WriteHeader(exchange.Answer.Status)
	io.WriteString(w, answer)
}

// filled puts the latest proposals' ids in an answer that names them.
func (s *repliesServer) filled(answer string) string {
	for place, query := range map[string]string{
		"{{proposal}}": `select p.id::text`,
		"{{hash}}":     `select p.content_hash`,
	} {
		if !strings.Contains(answer, place) {
			continue
		}
		answer = strings.ReplaceAll(answer, place, value[string](s.t, s.client, query+` from public.assistant_events e
			join public.assistant_proposals p on p.id::text = e.payload->>'proposal_id' where e.type = 'proposal' order by e.id desc limit 1`))
	}

	return answer
}

var repliesEnvironment = map[string]string{
	"IOT_ASSISTANT_ENABLED": "true", "IOT_HELP_AI_ENABLED": "true", "IOT_ASSISTANT_PROVIDER": "openai", "IOT_ADAPTERS_ENABLED": "true",
	"IOT_ASSISTANT_RUN_BUDGET_USD": "0.25", "IOT_ASSISTANT_DAILY_BUDGET_USD": "5", "IOT_WEBHOOK_PUBLIC_URL": "https://hooks.example.test",
	"OPENAI_API_KEY": "sk-recorded-environment-openai-0001", "ANTHROPIC_API_KEY": "sk-ant-recorded-environment-0002",
}

// repliesStart is the application with the recording's fixtures, its provider and
// adapter manager the server's.
func repliesStart(t *testing.T) (*laraveltest.Client, *repliesServer) {
	t.Helper()
	server := &repliesServer{t: t, recording: repliesRead(t), names: repliesNames{}}
	listening := httptest.NewServer(server)
	t.Cleanup(listening.Close)
	env := map[string]string{"OPENAI_URL": listening.URL + "/openai/v1", "ANTHROPIC_URL": listening.URL + "/anthropic/v1",
		"IOT_ADAPTER_MANAGER_URL": listening.URL, "IOT_ADAPTER_MANAGER_TOKEN": tests.ManagerToken, "IOT_FIRMWARE_PATH": filepath.Join(tests.Root(), "firmware"), "IOT_CONTRACTS_PATH": filepath.Join(tests.Root(), "contracts")}
	for name, value := range repliesEnvironment {
		env[name] = value
	}
	client, _ := tests.NewWithProviders(t, env)
	server.client = client
	repliesRecorded = tests.RecordedAt(t).UTC()
	for path, content := range server.recording.Files {
		written, err := base64.StdEncoding.DecodeString(content)
		if err != nil {
			t.Fatal(err)
		}
		path = filepath.Join(tests.LocalDisk(t), path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, written, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	exec(t, client, server.recording.Setup)

	return client, server
}

// repliesWrite is the queue running a reply's job, which has one try.
func repliesWrite(t *testing.T, client *laraveltest.Client, run string) {
	t.Helper()
	job := assistant.RunAssistant{Run: run}
	if err := job.Handle(client.Context()); err != nil {
		if err := job.Failed(client.Context(), err); err != nil {
			t.Fatal(err)
		}
	}
}

func Test_kept_replies(t *testing.T) {
	client, server := repliesStart(t)
	for i := range server.recording.Steps {
		step := &server.recording.Steps[i]
		if step.SQL != "" {
			exec(t, client, step.SQL)

			continue
		}
		server.step, server.asked = step, 0
		repliesWrite(t, client, step.Run)
		if server.asked < len(step.Exchanges) {
			t.Errorf("%s: asked %d times, PHP %d", step.Name, server.asked, len(step.Exchanges))
		}
		if status := value[string](t, client, `select status from public.assistant_runs where id = ?::uuid`, step.Run); status != step.Status {
			t.Errorf("%s: %s, in PHP %s", step.Name, status, step.Status)
		}
	}
	var got, want map[string]any
	left := value[string](t, client, server.recording.Effects.SQL)
	if err := json.Unmarshal([]byte(server.names.of(left)), &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(server.recording.Effects.Result, &want); err != nil {
		t.Fatal(err)
	}
	repliesCharged(want)
	for part := range want {
		if found := repliesDifference(part, got[part], want[part]); found != "" {
			t.Errorf("left %s", found)
		}
	}
}

// repliesCharged are the recorded costs that spec 045 changed on purpose: a reply that
// failed or was cancelled is charged for the steps it had, and what Claude kept of a
// prompt at its own price (research R2). By the reply's place among the recorded ones.
func repliesCharged(want map[string]any) {
	runs, spent := want["runs"].([]any), 0.0
	for i, cost := range map[int]float64{19: 0.00126, 24: 0.00126, 28: 0.00126, 45: 0.00126, 30: 0.000336, 31: 0.000168, 32: 0.000336, 34: 0.000336, 36: 0.000336} {
		run := runs[i].(map[string]any)
		spent += cost - run["cost_usd"].(float64)
		run["cost_usd"] = cost
		if status := run["status"]; status == "failed" || status == "cancelled" {
			run["usage"] = map[string]any{"input_tokens": 1200.0, "output_tokens": 80.0, "cache_read_input_tokens": 256.0, "cache_write_input_tokens": nil, "reasoning_tokens": 12.0}
		}
	}
	day := want["budgets"].([]any)[0].(map[string]any)
	day["spent_usd"] = math.Round((day["spent_usd"].(float64)+spent)*1e6) / 1e6
}

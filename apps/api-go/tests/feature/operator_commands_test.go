package feature_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.laravel.com/crypt"

	"app/tests"
)

// devices:export-gateway writes a provisioned gateway's settings to a new file only its
// owner reads, as PHP's json_encode(JSON_PRETTY_PRINT) writes them, and refuses a path,
// broker or CA it cannot use, and a gateway that is not provisioned.
func Test_devices_export_gateway_writes_what_PHP_writes(t *testing.T) {
	client := tests.New(t)
	password, err := crypt.EncryptString(client.Context(), "gateway-secret")
	if err != nil {
		t.Fatal(err)
	}
	exec(t, client, `insert into public.sparkplug_connections (id, uuid, organization_id, name, group_id, host_id, username, password, status, created_at, updated_at)
		values (989401, '00000000-0000-4000-8000-0000000e9401', (select id from public.organizations where slug = 'acme-manufacturing'), 'Export',
			'export-group', 'export-host', 'host-export', 'not read', 'ready', now(), now()),
			(989402, '00000000-0000-4000-8000-0000000e9402', (select id from public.organizations where slug = 'acme-manufacturing'), 'Export failed',
			'export-failed', 'export-failed-host', 'host-export-failed', 'not read', 'failed', now(), now())`)
	exec(t, client, `insert into public.sparkplug_gateways (uuid, organization_id, sparkplug_connection_id, edge_node_id, name, username, password, presence, created_at, updated_at)
		values ('00000000-0000-4000-8000-0000000e9411', (select id from public.organizations where slug = 'acme-manufacturing'), 989401, 'edge/1', 'Exported',
			'edge-export', '`+password+`', 'offline', now(), now()),
			('00000000-0000-4000-8000-0000000e9412', (select id from public.organizations where slug = 'acme-manufacturing'), 989401, 'edge-2', 'Unmanaged',
			null, null, 'offline', now(), now()),
			('00000000-0000-4000-8000-0000000e9413', (select id from public.organizations where slug = 'acme-manufacturing'), 989402, 'edge-3', 'Not ready',
			'edge-not-ready', '`+password+`', 'offline', now(), now())`)
	folder := t.TempDir()
	output := filepath.Join(folder, "gateway.json")
	client.Command("devices:export-gateway 00000000-0000-4000-8000-0000000e9411 --output=" + output + " --ca=/etc/iot/ca.pem").AssertSuccessful()
	written, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	want := `{
    "broker_url": "ssl:\/\/mqtt:8883",
    "group_id": "export-group",
    "host_id": "export-host",
    "edge_node_id": "edge\/1",
    "username": "edge-export",
    "password": "gateway-secret",
    "ca_file": "\/etc\/iot\/ca.pem"
}`
	if string(written) != want {
		t.Errorf("wrote %s", written)
	}
	if info, err := os.Stat(output); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the file is %v (%v)", info.Mode(), err)
	}
	for _, refused := range []struct{ line, said string }{
		{"devices:export-gateway 00000000-0000-4000-8000-0000000e9411 --output=" + output + " --ca=/etc/iot/ca.pem",
			"Provide a new absolute output path in an existing directory, an ssl:// broker URL, and an absolute CA path."},
		{"devices:export-gateway 00000000-0000-4000-8000-0000000e9411 --output=relative.json --ca=/etc/iot/ca.pem",
			"Provide a new absolute output path in an existing directory, an ssl:// broker URL, and an absolute CA path."},
		{"devices:export-gateway 00000000-0000-4000-8000-0000000e9411 --output=" + filepath.Join(folder, "missing", "g.json") + " --ca=/etc/iot/ca.pem",
			"Provide a new absolute output path in an existing directory, an ssl:// broker URL, and an absolute CA path."},
		{"devices:export-gateway 00000000-0000-4000-8000-0000000e9411 --output=" + filepath.Join(folder, "b.json") + " --broker=tcp://mqtt:1883 --ca=/etc/iot/ca.pem",
			"Provide a new absolute output path in an existing directory, an ssl:// broker URL, and an absolute CA path."},
		{"devices:export-gateway 00000000-0000-4000-8000-0000000e9411 --output=" + filepath.Join(folder, "c.json"),
			"Provide a new absolute output path in an existing directory, an ssl:// broker URL, and an absolute CA path."},
		{"devices:export-gateway 00000000-0000-4000-8000-0000000e9412 --output=" + filepath.Join(folder, "d.json") + " --ca=/etc/iot/ca.pem",
			"Register and provision this gateway before exporting its configuration."},
		{"devices:export-gateway 00000000-0000-4000-8000-0000000e9413 --output=" + filepath.Join(folder, "e.json") + " --ca=/etc/iot/ca.pem",
			"Register and provision this gateway before exporting its configuration."},
		{"devices:export-gateway 00000000-0000-4000-8000-0000000e9499 --output=" + filepath.Join(folder, "f.json") + " --ca=/etc/iot/ca.pem",
			`No query results for model [App\Domain\Devices\Models\SparkplugGateway].`},
	} {
		result := client.Command(refused.line).AssertExitCode(1)
		if !strings.Contains(result.Stdout+result.Stderr, refused.said) {
			t.Errorf("%s: said %s%s", refused.line, result.Stdout, result.Stderr)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(folder, "*.json")); len(left) != 1 {
		t.Errorf("files written: %v", left)
	}
}

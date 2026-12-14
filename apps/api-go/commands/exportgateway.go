package commands

import (
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/crypt"
	"go.laravel.com/db"

	"app/support/php"
	"app/support/settings"
)

// ExportGateway is the PHP application's `devices:export-gateway`: a registered
// gateway's private settings written to a new file only its owner can read, for an
// operator to install on the gateway.
type ExportGateway struct {
	output, broker, ca string
}

func (*ExportGateway) Name() string { return "devices:export-gateway" }

func (*ExportGateway) Description() string {
	return "Export private credentials for an operator to install on a registered gateway."
}

func (*ExportGateway) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "GATEWAY", Description: "Gateway UUID", Required: true}}
}

func (c *ExportGateway) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.output, "output", "", "New absolute private file path")
	flags.StringVar(&c.broker, "broker", "", "TLS broker URL reachable by the gateway")
	flags.StringVar(&c.ca, "ca", "", "Absolute CA certificate path on the gateway")
}

func (c *ExportGateway) Run(ctx context.Context, out *console.Console) error {
	broker := c.broker
	if broker == "" {
		broker = settings.From(ctx).BrokerURL
	}
	_, exists := os.Lstat(c.output)
	folder, folderErr := os.Stat(filepath.Dir(c.output))
	if !strings.HasPrefix(c.output, "/") || exists == nil || folderErr != nil || !folder.IsDir() ||
		!strings.HasPrefix(broker, "ssl://") || !strings.HasPrefix(c.ca, "/") {
		out.Error("Provide a new absolute output path in an existing directory, an ssl:// broker URL, and an absolute CA path.")

		return console.Exit(1)
	}
	gateways, err := db.Select[struct {
		EdgeNodeID         string
		Username, Password *string
		GroupID, HostID    string
		Status             string
	}](ctx, `select gateway.edge_node_id, gateway.username, gateway.password, connection.group_id, connection.host_id, connection.status
		from public.sparkplug_gateways gateway join public.sparkplug_connections connection on connection.id = gateway.sparkplug_connection_id
		where gateway.uuid = ?::uuid limit 1`, out.Args[0])
	if err != nil {
		return err
	}
	if len(gateways) == 0 {
		return errors.New(`No query results for model [App\Domain\Devices\Models\SparkplugGateway].`)
	}
	gateway := gateways[0]
	password := ""
	if gateway.Password != nil {
		if password, err = crypt.DecryptString(ctx, *gateway.Password); err != nil {
			return err
		}
	}
	if gateway.Username == nil || *gateway.Username == "" || password == "" || gateway.Status != "ready" {
		out.Error("Register and provision this gateway before exporting its configuration.")

		return console.Exit(1)
	}
	// json_encode with JSON_PRETTY_PRINT, as the PHP command writes it.
	var file strings.Builder
	file.WriteString("{\n")
	for i, entry := range [][2]string{{"broker_url", broker}, {"group_id", gateway.GroupID}, {"host_id", gateway.HostID},
		{"edge_node_id", gateway.EdgeNodeID}, {"username", *gateway.Username}, {"password", password}, {"ca_file", c.ca}} {
		file.WriteString("    " + php.EncodeStored(entry[0], false) + ": " + php.EncodeStored(entry[1], false))
		if i < 6 {
			file.WriteString(",")
		}
		file.WriteString("\n")
	}
	file.WriteString("}")
	mask := syscall.Umask(0o077)
	defer syscall.Umask(mask)
	written, err := os.OpenFile(c.output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return errors.New("The private output file could not be created.")
	}
	if _, err := written.WriteString(file.String()); err != nil {
		written.Close()

		return err
	}
	if err := written.Close(); err != nil {
		return err
	}
	out.Info("Private gateway configuration written to " + c.output + ".")

	return nil
}

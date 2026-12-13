// Package broker gives MQTT clients their broker access (BrokerProvisioner): Mosquitto's
// Dynamic Security is changed only through broker-admin (ADR-019), which replaces a
// client's password and rules and denies everything else.
package broker

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"app/support/php"
	"app/support/settings"
)

// Unavailable is the 503 a request ends with when broker-admin cannot be asked or
// refuses (`abort_unless(..., 503, ...)`).
type Unavailable struct{ Message string }

func (u *Unavailable) Error() string { return u.Message }

func rule(action, topic string) *php.Object {
	out := php.NewObject()
	out.Set("permission", "allow")
	out.Set("action", action)
	out.Set("topic", topic)

	return out
}

// Gateway lets an Edge Node publish its births, data and deaths and hear its commands
// and the host's state.
func Gateway(ctx context.Context, username, password, groupID, edgeNodeID, hostID string) error {
	root := "spBv1.0/" + groupID + "/"
	rules := php.List{}
	for _, kind := range []string{"NBIRTH", "NDATA", "NDEATH"} {
		rules = append(rules, rule("publish", root+kind+"/"+edgeNodeID))
	}
	for _, kind := range []string{"DBIRTH", "DDATA", "DDEATH"} {
		rules = append(rules, rule("publish", root+kind+"/"+edgeNodeID+"/+"))
	}
	rules = append(rules, rule("subscribe", root+"NCMD/"+edgeNodeID), rule("subscribe", root+"DCMD/"+edgeNodeID+"/+"),
		rule("subscribe", "spBv1.0/STATE/"+hostID))

	return provision(ctx, username, password, rules)
}

// Connection lets a host application hear every Edge Node of its group, command them,
// and keep its own state.
func Connection(ctx context.Context, username, password, groupID, hostID string) error {
	root := "spBv1.0/" + groupID + "/"
	rules := php.List{}
	for _, kind := range []string{"NBIRTH", "NDATA", "NDEATH"} {
		rules = append(rules, rule("subscribe", root+kind+"/+"))
	}
	for _, kind := range []string{"DBIRTH", "DDATA", "DDEATH"} {
		rules = append(rules, rule("subscribe", root+kind+"/+/+"))
	}
	rules = append(rules, rule("publish", root+"NCMD/+"), rule("publish", root+"DCMD/+/+"), rule("all", "spBv1.0/STATE/"+hostID))

	return provision(ctx, username, password, rules)
}

func provision(ctx context.Context, username, password string, rules php.List) error {
	deployment := settings.From(ctx)
	if deployment.BrokerAdminToken == "" {
		return &Unavailable{"Broker provisioning is not configured."}
	}
	body := php.NewObject()
	body.Set("username", username)
	body.Set("password", password)
	body.Set("rules", rules)
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, strings.TrimRight(deployment.BrokerAdminURL, "/")+"/clients", strings.NewReader(string(php.Encode(body))))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+deployment.BrokerAdminToken)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")
	response, err := (&http.Client{Timeout: 30 * time.Second}).Do(request)
	if err != nil {
		// Laravel's client throws a ConnectionException: a server error.
		return fmt.Errorf("broker-admin: %w", err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return &Unavailable{"Broker credential or namespace provisioning failed."}
	}

	return nil
}

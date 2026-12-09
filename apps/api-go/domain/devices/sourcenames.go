package devices

import (
	"context"
	"encoding/json"
	"strings"

	"go.laravel.com/db"
)

// adapterSourceName is what a device's page calls the equipment behind an OPC UA
// adapter's source, as on the data source's Devices tab (T112); nil for other
// adapters and unknown sources. The directory leaves it out: PHP's list reads the
// adapter without its source.
func adapterSourceName(ctx context.Context, adapterUUID, sourceID string) (*string, error) {
	found, err := db.Select[struct {
		Source *string `json:"source"`
	}](ctx, `select source::text as source from public.device_adapters where uuid = ?::uuid`, adapterUUID)
	if err != nil || len(found) == 0 || found[0].Source == nil {
		return nil, err
	}
	var source struct {
		Type     string `json:"type"`
		PointMap struct {
			Equipment []struct {
				SourceID    json.RawMessage `json:"source_id"`
				DisplayName *string         `json:"display_name"`
			} `json:"equipment"`
		} `json:"point_map"`
	}
	if json.Unmarshal([]byte(*found[0].Source), &source) != nil || source.Type != "opcua" {
		return nil, nil
	}
	var ids []string
	display := map[string]string{}
	parents := map[string][]string{}
	for _, one := range source.PointMap.Equipment {
		id := phpText(one.SourceID)
		var segments []string
		for _, segment := range strings.Split(id, "/") {
			if segment != "" {
				segments = append(segments, segment)
			}
		}
		shown := id
		if len(segments) > 0 {
			shown = segments[len(segments)-1]
		}
		if one.DisplayName != nil && *one.DisplayName != "" {
			shown = *one.DisplayName
		}
		if _, seen := display[id]; !seen {
			ids = append(ids, id)
		}
		display[id] = shown
		if len(segments) > 0 {
			parents[id] = segments[:len(segments)-1]
		} else {
			parents[id] = nil
		}
	}
	names := sourceNamesOf(ids, display, parents)
	if name, known := names[sourceID]; known {
		return &name, nil
	}

	return nil, nil
}

// sourceNamesOf names each piece of equipment by its display name, adding as many of
// its parent path segments as it takes to tell equal names apart (AdapterService::sourceNames).
func sourceNamesOf(ids []string, display map[string]string, parents map[string][]string) map[string]string {
	depth := map[string]int{}
	for {
		names := map[string]string{}
		counts := map[string]int{}
		for _, id := range ids {
			above := parents[id]
			names[id] = strings.Join(append(append([]string{}, above[len(above)-depth[id]:]...), display[id]), " / ")
			counts[names[id]]++
		}
		changed := false
		for _, id := range ids {
			if counts[names[id]] > 1 && depth[id] < len(parents[id]) {
				depth[id]++
				changed = true
			}
		}
		if !changed {
			return names
		}
	}
}

// phpText is a JSON scalar as PHP's (string) cast gives it.
func phpText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}

	return strings.TrimSpace(string(raw))
}

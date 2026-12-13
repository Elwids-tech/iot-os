package integrations

import (
	"context"

	"app/support/php"
)

// Point is a point at an entity as EntityPoints::at reports it, with what the points
// page shows of it.
type Point struct {
	Entity, Device                              int64
	Name, State, Via, ParameterUUID, Key, Label string
	Unit                                        php.Value
}

// Points is EntityPoints::at: every point at the entities, in the order they were
// placed.
func Points(ctx context.Context, entities []int64) ([]Point, error) {
	found, err := pointsAt(ctx, entities)
	if err != nil {
		return nil, err
	}
	points := make([]Point, 0, len(found))
	for _, p := range found {
		uuid, _ := p.parameter.(string)
		points = append(points, Point{Entity: p.entity, Device: p.device, Name: p.name, State: p.state, Via: p.via, ParameterUUID: uuid,
			Key: p.key, Label: p.label, Unit: p.unit})
	}

	return points, nil
}

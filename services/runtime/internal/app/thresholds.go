package app

import (
	"context"
	"errors"
	"time"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/devices"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/storage"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/thresholds"
	"github.com/nats-io/nats.go"
)

// Parameter thresholds (spec 048). The evaluator reads committed telemetry with a
// consumer of its own, so that it and the workflows cannot delay each other. It needs no
// checkpoint: each state knows the latest reading it used, and readings it misses only
// leave its timers as they were.
const (
	thresholdConsumer = "threshold-evaluator-v1"
	thresholdBatch    = 100
	// defaultCurrent is how long a reading stands for the present where the device has no
	// offline-after time.
	defaultCurrent = 15 * time.Minute
	thresholdTick  = time.Second
)

// thresholdWindow is how long after it was observed a device's reading is current.
func (a *Application) thresholdWindow(device string, now time.Time) time.Duration {
	if window, ok := a.connectivity.offlineAfter(device, now); ok {
		return window
	}
	return defaultCurrent
}

// watched is what the device's readings are judged against, false for a device with no
// thresholds, which costs the evaluator no database work.
func (a *Application) watched(device string) (thresholds.Watch, bool) {
	value, ok := a.thresholdWatches.Load(device)
	if !ok {
		return thresholds.Watch{}, false
	}
	return value.(thresholds.Watch), true
}

func (a *Application) watch(watch thresholds.Watch) {
	// A device with nothing left to watch stays, for its revision.
	a.thresholdWatches.Store(watch.Document.DeviceUUID, watch)
}

// loadThresholds restores the documents held, so that evaluation resumes without the
// control plane.
func (a *Application) loadThresholds(ctx context.Context) error {
	documents, err := a.Store.ThresholdDocuments(ctx)
	if err != nil {
		return err
	}
	for _, document := range documents {
		watch, err := thresholds.Prepare(document)
		if err != nil {
			a.Logger.Error("stored thresholds could not be read", "device", document.DeviceUUID, "error", err)
			continue
		}
		a.watch(watch)
	}
	return nil
}

// applyThresholds takes a device's document; see Store.ApplyThresholds for answer.
func (a *Application) applyThresholds(document thresholds.Document, answer bool) error {
	unlock := a.lockDevice(document.DeviceUUID)
	defer unlock()
	now := time.Now().UTC()
	result, err := a.Store.ApplyThresholds(a.ctx, document, now, a.thresholdWindow(document.DeviceUUID, now), answer)
	if err != nil {
		return err
	}
	if result.Refused != "" {
		a.Logger.Warn("thresholds refused", "device", document.DeviceUUID, "revision", document.Revision, "reason", result.Refused)
	}
	if result.Watch != nil {
		a.watch(*result.Watch)
	}
	return nil
}

// syncThresholds takes the documents of the state snapshot that are newer than those
// held, which is all of them for a runtime that starts empty.
func (a *Application) syncThresholds(documents []thresholds.Document) {
	for _, document := range documents {
		if held, ok := a.watched(document.DeviceUUID); !document.Addressed() || (ok && held.Document.Revision >= document.Revision) {
			continue
		}
		if err := a.applyThresholds(document, false); err != nil {
			a.Logger.Warn("thresholds from the state snapshot deferred", "device", document.DeviceUUID, "error", err)
		}
	}
}

// evaluateThresholds judges one committed message against its device's thresholds.
func (a *Application) evaluateThresholds(ctx context.Context, data []byte) error {
	var event devices.CommittedTelemetry
	if err := storage.Decode(data, &event); err != nil {
		return permanent(err)
	}
	if _, ok := a.watched(event.DeviceUUID); !ok {
		return nil
	}
	unlock := a.lockDevice(event.DeviceUUID)
	defer unlock()
	watch, ok := a.watched(event.DeviceUUID)
	if !ok || watch.Document.OrganizationUUID != event.OrganizationUUID {
		return nil
	}
	for _, reading := range event.Readings {
		if _, judged := watch.Rules[reading.ParameterUUID]; judged {
			return a.Store.EvaluateThresholds(ctx, watch, event.Readings, a.thresholdWindow(event.DeviceUUID, time.Now().UTC()))
		}
	}
	return nil
}

// tickThresholds makes the changes whose holds completed with no new reading. A device
// that fails does not hold back the others.
func (a *Application) tickThresholds(ctx context.Context, now time.Time) error {
	due, err := a.Store.DueThresholds(ctx, now, 500)
	if err != nil {
		return err
	}
	var failed error
	for _, device := range due {
		if err := func() error {
			unlock := a.lockDevice(device)
			defer unlock()
			watch, ok := a.watched(device)
			if !ok {
				return nil
			}
			return a.Store.TickThresholds(ctx, watch, now, a.thresholdWindow(device, now))
		}(); err != nil {
			failed = errors.Join(failed, err)
		}
	}
	return failed
}

func (a *Application) thresholdSubscription() (*nats.Subscription, error) {
	_, err := a.JS.ConsumerInfo(devices.CommittedTelemetryStream, thresholdConsumer)
	if errors.Is(err, nats.ErrConsumerNotFound) {
		// Starting at new readings: a hold can only begin once thresholds are in force, and
		// the latest reading of each parameter is read from storage then.
		_, err = a.JS.AddConsumer(devices.CommittedTelemetryStream, &nats.ConsumerConfig{Durable: thresholdConsumer, DeliverPolicy: nats.DeliverNewPolicy,
			AckPolicy: nats.AckExplicitPolicy, AckWait: 30 * time.Second, MaxAckPending: thresholdBatch, FilterSubject: devices.CommittedTelemetrySubject, ReplayPolicy: nats.ReplayInstantPolicy})
	}
	if err != nil {
		return nil, err
	}
	return a.JS.PullSubscribe(devices.CommittedTelemetrySubject, thresholdConsumer, nats.Bind(devices.CommittedTelemetryStream, thresholdConsumer))
}

// runThresholds reads committed telemetry until ctx ends. Messages are judged in stream
// order; one that fails for now is retried with the rest held behind it.
func (a *Application) runThresholds(ctx context.Context) {
	var sub *nats.Subscription
	wait := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}
	ticked := time.Time{}
	for ctx.Err() == nil {
		if sub == nil {
			next, err := a.thresholdSubscription()
			if err != nil {
				a.Logger.Warn("threshold evaluation deferred", "error", err)
				wait(5 * time.Second)
				continue
			}
			sub = next
		}
		messages, err := sub.Fetch(thresholdBatch, nats.MaxWait(thresholdTick))
		if err != nil && !errors.Is(err, nats.ErrTimeout) {
			if ctx.Err() != nil {
				return
			}
			a.Logger.Warn("threshold consumer deferred", "error", err)
			_ = sub.Unsubscribe()
			sub = nil
			wait(time.Second)
			continue
		}
		for i, message := range messages {
			if !a.judgeMessage(ctx, message, messages[i+1:], wait) {
				return
			}
		}
		// Timers complete on the tick only when no reading is waiting that might break them.
		if len(messages) == thresholdBatch || time.Since(ticked) < thresholdTick {
			continue
		}
		info, err := a.JS.ConsumerInfo(devices.CommittedTelemetryStream, thresholdConsumer)
		if err != nil {
			if errors.Is(err, nats.ErrConsumerNotFound) {
				_ = sub.Unsubscribe()
				sub = nil
			}
			continue
		}
		if info.NumPending == 0 {
			ticked = time.Now()
			if err := a.tickThresholds(ctx, ticked.UTC()); err != nil && ctx.Err() == nil {
				a.Logger.Warn("threshold timers deferred", "error", err)
			}
		}
	}
}

// judgeMessage judges and acknowledges one message, retrying until it can; false when the
// runtime is stopping.
func (a *Application) judgeMessage(ctx context.Context, message *nats.Msg, waiting []*nats.Msg, wait func(time.Duration) bool) bool {
	for attempt := uint64(1); ; attempt++ {
		err := a.evaluateThresholds(ctx, message.Data)
		if isPermanent(err) {
			if letter := a.deadLetter(thresholdConsumer, message, err); letter != nil {
				err = letter
			} else {
				a.deadLetters.Add(1)
				a.Logger.Error("committed telemetry dead-lettered", "consumer", thresholdConsumer, "error", err)
				err = nil
			}
		}
		if err == nil {
			_ = message.Ack()
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		a.Logger.Warn("threshold evaluation deferred", "attempts", attempt, "error", err)
		_ = message.InProgress()
		for _, held := range waiting {
			_ = held.InProgress()
		}
		if !wait(min(retryDelay(attempt), 20*time.Second)) {
			return false
		}
	}
}

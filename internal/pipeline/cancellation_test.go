package pipeline

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

// Cancel from a deterministic checkpoint instead of relying on wall-clock
// timing. The underlying Context still supplies the normal Done/Err contract.
type checkpointContext struct {
	context.Context
	cancel context.CancelFunc
	left   int
}

func (c *checkpointContext) Err() error {
	c.left--
	if c.left == 0 {
		c.cancel()
	}
	return c.Context.Err()
}

func cancelAt(t *testing.T, checkpoint int) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return &checkpointContext{Context: ctx, cancel: cancel, left: checkpoint}
}

func cancellationRequest() Request {
	comparison, sweep := 3, 6
	return Request{RunnerLimit: 2, ComparisonRunnerLimit: &comparison, SweepMaxRunners: &sweep,
		Jobs: []Job{
			{ID: "a", DurationMS: 5},
			{ID: "b", DurationMS: 1, DependsOn: []string{"a"}},
			{ID: "c", DurationMS: 2, DependsOn: []string{"a"}},
			{ID: "d", DurationMS: 3, DependsOn: []string{"b", "c"}},
		},
	}
}

func TestAnalyzeContextCancellation(t *testing.T) {
	req := cancellationRequest()
	want, err := Analyze(req)
	if err != nil {
		t.Fatal(err)
	}
	got, err := AnalyzeContext(context.Background(), req)
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("uncanceled result changed", err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, stop := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer stop()
	for _, ctx := range []context.Context{canceled, expired, cancelAt(t, 2), cancelAt(t, 8)} {
		got, err := AnalyzeContext(ctx, req)
		if !errors.Is(err, ctx.Err()) || err == nil || !reflect.DeepEqual(got, Result{}) {
			t.Fatalf("expected no partial result after cancellation, got %+v, %v", got, err)
		}
	}
}

func TestSchedulerAndSweepCancellation(t *testing.T) {
	req := cancellationRequest()
	g, err := buildGraph(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	remaining := map[string]int64{"a": 10, "b": 4, "c": 5, "d": 3}
	slots, end, err := schedule(cancelAt(t, 3), g, remaining, req.RunnerLimit)
	if !errors.Is(err, context.Canceled) || slots != nil || end != 0 {
		t.Fatalf("partial schedule escaped: %v, %d, %v", slots, end, err)
	}
	base, err := Analyze(Request{Jobs: req.Jobs, RunnerLimit: req.RunnerLimit})
	if err != nil {
		t.Fatal(err)
	}
	// The first capacity point starts a simulation; cancellation while that
	// simulation is in flight discards the entire sweep.
	sweep, err := sweepCapacity(cancelAt(t, 4), g, remaining, base, 6)
	if !errors.Is(err, context.Canceled) || sweep != nil {
		t.Fatalf("partial sweep escaped: %+v, %v", sweep, err)
	}
	got, err := Analyze(req)
	if err != nil || len(got.CapacitySweep.Points) != 6 {
		t.Fatal("subsequent analysis failed", err)
	}
}

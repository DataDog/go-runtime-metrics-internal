//go:build go1.26

package runtimemetrics

import (
	"log/slog"
	"runtime"
	"runtime/metrics"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSupportedMetricsGo126(t *testing.T) {
	supported := supportedMetrics()
	for _, name := range []string{
		"/gc/cleanups/executed:cleanups",
		"/gc/cleanups/queued:cleanups",
		"/gc/finalizers/executed:finalizers",
		"/gc/finalizers/queued:finalizers",
		"/sched/goroutines-created:goroutines",
		"/sched/goroutines/not-in-go:goroutines",
		"/sched/goroutines/runnable:goroutines",
		"/sched/goroutines/running:goroutines",
		"/sched/goroutines/waiting:goroutines",
		"/sched/threads/total:threads",
	} {
		require.True(t, slices.ContainsFunc(supported, func(desc metrics.Description) bool {
			return desc.Name == name
		}), "missing metric %s", name)
	}
}

func TestGo126GCMetrics(t *testing.T) {
	mock := &statsdClientMock{}
	rms := newRuntimeMetricStore(supportedMetrics(), mock, slog.Default(), nil)

	callbackRan := make(chan struct{}, 2)
	runtime.AddCleanup(new(*int), func(struct{}) { callbackRan <- struct{}{} }, struct{}{})
	runtime.SetFinalizer(new(*int), func(**int) { callbackRan <- struct{}{} })

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		runtime.GC()
		require.Len(c, callbackRan, 2, "cleanup and finalizer did not run")

		rms.report()
		calls := mock.GaugeCalls()
		for _, suffix := range []string{
			".gc_cleanups_executed.cleanups",
			".gc_cleanups_queued.cleanups",
			".gc_finalizers_executed.finalizers",
			".gc_finalizers_queued.finalizers",
		} {
			matches := mockCallsWithSuffix(calls, suffix)
			require.True(c, slices.ContainsFunc(matches, func(call statsdCall[float64]) bool {
				return call.value > 0
			}), "missing positive gauge for %s", suffix)
		}
	}, 5*time.Second, 10*time.Millisecond)
}

// TestGo126Metrics verifies that the new Go 1.26 goroutine and thread metrics
// flow through the reporting pipeline and produce statsd output.
func TestGo126Metrics(t *testing.T) {
	t.Run("Non-Cumulative", func(t *testing.T) {
		mock, _ := reportMetric("/sched/threads/total:threads", metrics.KindUint64)
		require.Greater(t, mockCallWithSuffix(t, mock.GaugeCalls(), ".sched_threads_total.threads").value, 0.0)
	})

	t.Run("Cumulative", func(t *testing.T) {
		mock, rms := reportMetric("/sched/goroutines-created:goroutines", metrics.KindUint64)

		// Create goroutines to increment the counter
		done := make(chan struct{})
		for i := 0; i < 10; i++ {
			go func() {
				<-done
			}()
		}
		defer close(done)

		rms.report()
		calls := mockCallsWithSuffix(mock.GaugeCalls(), ".sched_goroutines_created.goroutines")
		require.GreaterOrEqual(t, len(calls), 1)
		require.Greater(t, calls[len(calls)-1].value, 0.0)
	})
}

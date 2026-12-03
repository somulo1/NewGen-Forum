package engine

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Metrics carry no organisation or person labels: they size the platform, the call records serve each organisation.
var (
	endedTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "callcenter_calls_ended_total", Help: "Calls ended, by direction and result.",
	}, []string{"direction", "result"})
	answerSeconds = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name: "callcenter_answer_seconds", Help: "From the call reaching the engine to someone answering.",
		Buckets: []float64{0.5, 1, 2, 3, 5, 8, 13, 20, 30, 60},
	}, []string{"direction"})
	queueWaitSeconds = promauto.NewHistogram(prometheus.HistogramOpts{
		Name: "callcenter_queue_wait_seconds", Help: "How long answered queue callers waited.",
		Buckets: []float64{1, 5, 10, 20, 30, 60, 120, 300, 600},
	})
	activeCalls = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "callcenter_active_calls", Help: "Calls in progress on each Asterisk node served by this replica.",
	}, []string{"node"})
	waitingCalls = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "callcenter_waiting_calls", Help: "Callers waiting in queues on each node served by this replica.",
	}, []string{"node"})
)

func observeAnswer(direction string, d time.Duration) {
	answerSeconds.WithLabelValues(direction).Observe(d.Seconds())
}
func observeEnd(direction, result string) { endedTotal.WithLabelValues(direction, result).Inc() }

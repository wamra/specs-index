package refine

import "time"

// Scaling constants (a timeout ends the epoch at once). An epoch is a stretch of requests over which throughput
// is measured: long enough to ride out the burstiness of a few consumers
// finishing, short enough to react within a minute on a slow model.
const (
	epochMinRequests = 3
	scaleMargin      = 0.15 // throughput gain that makes another consumer worth keeping
	queueLatency     = 0.9  // per-item latency growth, as a share of the proportional growth, that says the server only queues
	queueGain        = 1.4  // a gain this large is kept even if latency grows
	latencySpike     = 2.5  // per-item latency over the best seen at fewer consumers that makes one go
	firstHold        = 2    // epochs to wait before trying one more consumer after a failed try
	maxHold          = 64
	cleanToGrow      = 3 // clean epochs before the batch grows back
)

// scaler decides how many requests are open at once and how many questions
// go in one, from what the requests it has seen did. It starts with one
// consumer and the largest batch, and:
//   - adds a consumer when the last epoch gained enough throughput (items
//     answered per second) over the one before, one at a time;
//   - takes the added consumer away when the gain was small, or the time per
//     item grew in proportion to the consumers (the server only queues), and
//     waits longer each time before trying again;
//   - on a timeout takes a consumer away, or halves the batch when there is
//     one;
//   - on truncated answers or many invalid items halves the batch;
//   - grows the batch back slowly after clean epochs.
//
// It reads no clock and no server: the drain feeds it requests and times.
type scaler struct {
	maxConsumers, maxBatch int
	n, batch               int

	bestN         int
	best, bestLat float64 // items per second, seconds per item, at bestN
	probing       bool
	hold, holdLen int
	clean         int

	start                        time.Time
	reqs, items, asked           int
	took                         time.Duration
	timeouts, truncated, invalid int
	epochs                       int
}

func newScaler(maxConsumers, maxBatch int, now time.Time) *scaler {
	maxConsumers, maxBatch = max(maxConsumers, 1), max(maxBatch, 1)
	return &scaler{maxConsumers: maxConsumers, maxBatch: maxBatch, n: 1, bestN: 1, batch: maxBatch, holdLen: firstHold, start: now}
}

// consumers is the number of requests to have open, and batchItems the most
// questions to put in one.
func (s *scaler) consumers() int  { return s.n }
func (s *scaler) batchItems() int { return s.batch }

// settled is the number of consumers that gave the best throughput so far.
func (s *scaler) settled() int {
	if s.best > 0 {
		return s.bestN
	}
	return s.n
}

// record adds one finished request.
func (s *scaler) record(r reqStat, now time.Time) {
	s.reqs++
	s.items += r.valid
	s.asked += r.asked
	s.took += r.took
	switch {
	case r.timeout:
		// no epoch of requests that each take the whole time limit
		s.timeouts++
		s.endEpoch(now)
		return
	case r.truncated:
		s.truncated++
	default:
		s.invalid += r.asked - r.valid
	}
	if s.reqs >= max(epochMinRequests, 2*s.n) {
		s.endEpoch(now)
	}
}

func (s *scaler) endEpoch(now time.Time) {
	dur := max(now.Sub(s.start), time.Millisecond).Seconds()
	tp := float64(s.items) / dur
	lat := 0.0
	if s.asked > 0 {
		lat = s.took.Seconds() / float64(s.asked)
	}
	timeouts, truncated, invalid, asked := s.timeouts, s.truncated, s.invalid, s.asked
	s.start, s.reqs, s.items, s.asked, s.took, s.timeouts, s.truncated, s.invalid = now, 0, 0, 0, 0, 0, 0, 0
	s.epochs++

	switch {
	case timeouts > 0:
		if s.n > 1 {
			s.n--
		} else {
			s.batch = max(s.batch/2, 1)
		}
		s.backOff()
		return
	case truncated > 0 || asked > 0 && invalid*4 > asked:
		s.batch = max(s.batch/2, 1)
		if s.probing && s.n > 1 {
			s.n--
		}
		s.backOff()
		return
	}
	if s.clean++; s.clean >= cleanToGrow && s.batch < s.maxBatch {
		s.batch = min(s.batch+max(s.batch/4, 1), s.maxBatch)
		s.clean = 0
	}
	if s.probing {
		s.probing = false
		grew := tp >= s.best*(1+scaleMargin)
		queues := s.n > 1 && s.bestLat > 0 && lat >= s.bestLat*float64(s.n)/float64(s.n-1)*queueLatency && tp < s.best*queueGain
		if grew && !queues {
			s.best, s.bestLat, s.bestN = tp, lat, s.n
			s.holdLen = firstHold
		} else {
			s.n--
			s.hold, s.holdLen = s.holdLen, min(s.holdLen*2, maxHold)
		}
	} else {
		if s.n > 1 && s.bestLat > 0 && lat > s.bestLat*latencySpike {
			s.n--
			s.hold, s.holdLen = s.holdLen, min(s.holdLen*2, maxHold)
		} else {
			s.best, s.bestLat, s.bestN = tp, lat, s.n
		}
		if s.hold > 0 {
			s.hold--
		}
	}
	if !s.probing && s.hold == 0 && s.n < s.maxConsumers {
		s.n++
		s.probing = true
	}
}

// backOff stops the try of one more consumer for a while.
func (s *scaler) backOff() {
	s.clean, s.probing = 0, false
	s.hold, s.holdLen = s.holdLen, min(s.holdLen*2, maxHold)
	s.best, s.bestN, s.bestLat = 0, s.n, 0
}

// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

// Stats is a point-in-time snapshot of the client's delivery counters.
type Stats struct {
	// Enqueued counts records accepted into the delivery queue.
	Enqueued uint64
	// Sent counts records delivered successfully.
	Sent uint64
	// Retried counts retried delivery attempts, not records.
	Retried uint64
	// QueueFull counts producer calls rejected with ErrQueueFull.
	QueueFull uint64
	// Failed counts records permanently dropped after the attempt budget was
	// exhausted, plus any panic recovered from Config.OnError.
	Failed uint64
}

// Stats returns a race-free snapshot of the delivery counters. It never
// contains the project key or any authentication material.
func (c *Client) Stats() Stats {
	if c.isNoop() {
		return Stats{}
	}
	return Stats{
		Enqueued:  c.counters.enqueued.Load(),
		Sent:      c.counters.sent.Load(),
		Retried:   c.counters.retried.Load(),
		QueueFull: c.counters.queueFull.Load(),
		Failed:    c.counters.failed.Load(),
	}
}

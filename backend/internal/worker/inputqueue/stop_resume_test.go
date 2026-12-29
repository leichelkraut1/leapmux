package inputqueue

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	leapmuxv1 "github.com/leapmux/leapmux/generated/proto/leapmux/v1"
)

func TestNextMessageAfterStop(t *testing.T) {
	t.Parallel()
	const (
		interrupted = leapmuxv1.AgentInputQueuePauseReason_AGENT_INPUT_QUEUE_PAUSE_REASON_INTERRUPTED
		manual      = leapmuxv1.AgentInputQueuePauseReason_AGENT_INPUT_QUEUE_PAUSE_REASON_MANUAL
	)
	message := func(id string) NewItem {
		return NewItem{
			ID: id, AgentID: "agent-1", Text: id, EndsStop: true,
			Kind: leapmuxv1.AgentInputKind_AGENT_INPUT_KIND_USER_MESSAGE,
		}
	}
	later := time.Now().Add(24 * time.Hour)
	for _, tc := range []struct {
		name    string
		reason  leapmuxv1.AgentInputQueuePauseReason
		waiting bool
		change  func(*NewItem)
		resumes bool
	}{
		{name: "goes out at once", reason: interrupted, resumes: true},
		{name: "waits behind another message", reason: interrupted, waiting: true},
		{name: "waits in a queue that the user paused", reason: manual},
		{name: "waits when it is scheduled", reason: interrupted, change: func(item *NewItem) { item.ScheduledAt = &later }},
		{name: "waits when the Worker puts it back", reason: interrupted, change: func(item *NewItem) { item.EndsStop = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, dispatcher, manager := newRecordingManager(t)
			_, err := manager.Pause(t.Context(), "agent-1", tc.reason)
			require.NoError(t, err)
			if tc.waiting {
				waiting := message("waiting")
				waiting.EndsStop = false
				_, err = manager.Enqueue(t.Context(), waiting)
				require.NoError(t, err)
			}
			item := message("next")
			if tc.change != nil {
				tc.change(&item)
			}
			snapshot, err := manager.Enqueue(t.Context(), item)
			require.NoError(t, err)
			assert.Equal(t, !tc.resumes, snapshot.Paused)
			if tc.resumes {
				require.Eventually(t, func() bool { return len(dispatcher.dispatches()) == 1 }, 5*time.Second, 5*time.Millisecond)
			} else {
				assert.Empty(t, dispatcher.dispatches())
			}
		})
	}
}

// The stopped turn can still run when the next message arrives. The message must
// wait for its end, and then go out with no resume.
func TestNextMessageAfterStopWaitsForTheStoppedTurn(t *testing.T) {
	t.Parallel()
	_, dispatcher, manager := newRecordingManager(t)
	_, err := manager.TurnStarted(t.Context(), "agent-1", false)
	require.NoError(t, err)
	_, err = manager.Pause(t.Context(), "agent-1", leapmuxv1.AgentInputQueuePauseReason_AGENT_INPUT_QUEUE_PAUSE_REASON_INTERRUPTED)
	require.NoError(t, err)
	snapshot, err := manager.Enqueue(t.Context(), NewItem{
		ID: "next", AgentID: "agent-1", Text: "next", EndsStop: true,
		Kind: leapmuxv1.AgentInputKind_AGENT_INPUT_KIND_USER_MESSAGE,
	})
	require.NoError(t, err)
	assert.False(t, snapshot.Paused)
	assert.Empty(t, dispatcher.dispatches())
	_, err = manager.TurnEnded(t.Context(), "agent-1")
	require.NoError(t, err)
	require.Eventually(t, func() bool { return len(dispatcher.dispatches()) == 1 }, 5*time.Second, 5*time.Millisecond)
}

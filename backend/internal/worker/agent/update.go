package agent

import (
	"context"
	"errors"
	"slices"

	leapmuxv1 "github.com/leapmux/leapmux/generated/proto/leapmux/v1"
)

var (
	ErrUpdateUnsupported = errors.New("LeapMux cannot update this agent")
	ErrUpdateRunning     = errors.New("an update already runs on this Worker. Wait for it to finish")
)

// UpdateProvider updates the program of one provider. It continues when the
// caller disconnects, because a phone can lock its screen during the download.
func (m *Manager) UpdateProvider(ctx context.Context, provider leapmuxv1.AgentProvider, opts Options) (*leapmuxv1.UpdateAgentProviderResponse, error) {
	reg, ok := m.registry.Registration(provider)
	if !ok || reg.Update == nil || reg.InspectInstallation == nil {
		return nil, ErrUpdateUnsupported
	}
	if !m.updating.TryLock() {
		return nil, ErrUpdateRunning
	}
	defer m.updating.Unlock()
	ctx = context.WithoutCancel(ctx)

	previous := reg.InspectInstallation(ctx, opts, Lookup{})
	if err := reg.Update(ctx, opts); err != nil {
		return nil, err
	}
	// An unreadable version leaves the field empty. The update itself succeeded.
	current := reg.InspectInstallation(ctx, opts, Lookup{})
	return &leapmuxv1.UpdateAgentProviderResponse{
		PreviousVersion: previous.Version,
		Version:         current.Version,
		RunningAgentIds: m.runningAgentIDs(provider),
	}, nil
}

func (m *Manager) runningAgentIDs(provider leapmuxv1.AgentProvider) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var ids []string
	for id, entry := range m.agents {
		if entry.agentProvider == provider && !entry.exiting {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

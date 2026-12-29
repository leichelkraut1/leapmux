package service

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	leapmuxv1 "github.com/leapmux/leapmux/generated/proto/leapmux/v1"
	"github.com/leapmux/leapmux/internal/worker/agent"
	"github.com/leapmux/leapmux/internal/worker/channel"
)

func (svc *Service) handleUpdateAgentProvider(
	ctx context.Context,
	_ channel.Caller,
	r *leapmuxv1.UpdateAgentProviderRequest,
	sender channel.ResponseWriter,
) {
	provider := r.GetProvider()
	opts := svc.baseAgentOptions("", "", provider)
	resp, err := svc.Agents.UpdateProvider(ctx, provider, opts)
	if errors.Is(err, agent.ErrUpdateRunning) || errors.Is(err, agent.ErrUpdateUnsupported) {
		sendFailedPrecondition(sender, err.Error())
		return
	}
	if err != nil {
		slog.Warn("agent update failed", "provider", provider, "error", err)
		sendFailedPrecondition(sender, svc.Agents.RedactProbeError(context.WithoutCancel(ctx), provider, opts, err))
		return
	}
	resp.RunningAgentIds = slices.DeleteFunc(resp.RunningAgentIds, func(id string) bool {
		return !svc.restartKeepsSession(id)
	})
	sendProtoResponse(sender, resp)
}

// restartKeepsSession is false for a session without a message, which has no
// saved history that a restart could resume.
func (svc *Service) restartKeepsSession(agentID string) bool {
	row, err := svc.Queries.GetAgentByID(bgCtx(), agentID)
	return err == nil && (row.PendingForkHandle != "" || svc.resolveResumeSessionIDForAgent(agentID, row) != "")
}

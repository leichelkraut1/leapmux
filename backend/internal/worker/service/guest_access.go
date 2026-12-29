package service

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	"github.com/leapmux/leapmux/channelwire"
	leapmuxv1 "github.com/leapmux/leapmux/generated/proto/leapmux/v1"
	leapmuxv1connect "github.com/leapmux/leapmux/generated/proto/leapmux/v1/leapmuxv1connect"
	"github.com/leapmux/leapmux/internal/worker/channel"
	"github.com/leapmux/leapmux/internal/worker/inputqueue"
)

// A guest is a channel user who does not own this Worker. The Hub names the root
// chats that the owner shared with the guest (channel.Caller.SharedAgents), and
// this file is the whole of what a guest may do with them. Everything that it
// does not list is refused.

// guestRule reads one request of a guest. It returns the agents that the request
// names, and false when the request does not decode or asks for more than a guest
// may have.
type guestRule func(payload []byte) (agentIDs []string, ok bool)

// guestRules lists every procedure that a guest may call.
var guestRules = map[string]guestRule{
	// Read.
	leapmuxv1connect.WorkerAgentServiceListAgentsProcedure:             guestListsAgents,
	leapmuxv1connect.WorkerAgentServiceListAgentMessagesProcedure:      guestAgent[leapmuxv1.ListAgentMessagesRequest](nil),
	leapmuxv1connect.WorkerAgentServiceGetAgentMessagesProcedure:       guestAgent[leapmuxv1.GetAgentMessagesRequest](nil),
	leapmuxv1connect.WorkerAgentServiceReconcileAgentMessagesProcedure: guestAgent[leapmuxv1.ReconcileAgentMessagesRequest](nil),
	leapmuxv1connect.WorkerAgentServiceGetAgentSpanMessagesProcedure:   guestAgent[leapmuxv1.GetAgentSpanMessagesRequest](nil),
	leapmuxv1connect.WorkerAgentServiceListLandmarksProcedure:          guestAgent[leapmuxv1.ListLandmarksRequest](nil),
	leapmuxv1connect.WorkerAgentServiceGetAgentReadPositionProcedure:   guestAgent[leapmuxv1.GetAgentReadPositionRequest](nil),
	leapmuxv1connect.WorkerAgentServiceListControlRequestsProcedure:    guestAgent[leapmuxv1.ListControlRequestsRequest](nil),

	// Act.
	leapmuxv1connect.WorkerAgentServiceInterruptAgentProcedure:              guestAgent[leapmuxv1.InterruptAgentRequest](nil),
	leapmuxv1connect.WorkerAgentServiceRetryAgentTurnProcedure:              guestAgent[leapmuxv1.RetryAgentTurnRequest](nil),
	leapmuxv1connect.WorkerAgentServiceRecordControlResponseProcedure:       guestAgent[leapmuxv1.RecordControlResponseRequest](nil),
	leapmuxv1connect.WorkerAgentServiceRespondAgentStartupPromptProcedure:   guestAgent[leapmuxv1.RespondAgentStartupPromptRequest](nil),
	leapmuxv1connect.WorkerAgentServiceApproveAutoReviewDenialProcedure:     guestAgent[leapmuxv1.ApproveAutoReviewDenialRequest](nil),
	leapmuxv1connect.WorkerAgentServiceAnswerControlProcedure:               guestAgent(guestMayAnswer),
	leapmuxv1connect.WorkerAgentServiceAnswerControlGroupProcedure:          guestAgent(guestMayAnswerGroup),
	leapmuxv1connect.WorkerAgentInputServiceEnqueueAgentInputProcedure:      guestAgent(guestMayEnqueue),
	leapmuxv1connect.WorkerAgentInputServiceUpdateQueuedAgentInputProcedure: guestAgent(guestMayUpdateInput),

	leapmuxv1connect.WorkerAgentInputServiceListAgentInputQueueProcedure:        guestAgent[leapmuxv1.ListAgentInputQueueRequest](nil),
	leapmuxv1connect.WorkerAgentInputServiceGetQueuedAgentInputProcedure:        guestAgent[leapmuxv1.GetQueuedAgentInputRequest](nil),
	leapmuxv1connect.WorkerAgentInputServiceBeginQueuedAgentInputEditProcedure:  guestAgent[leapmuxv1.BeginQueuedAgentInputEditRequest](nil),
	leapmuxv1connect.WorkerAgentInputServiceCancelQueuedAgentInputEditProcedure: guestAgent[leapmuxv1.CancelQueuedAgentInputEditRequest](nil),
	leapmuxv1connect.WorkerAgentInputServiceDeleteQueuedAgentInputProcedure:     guestAgent[leapmuxv1.DeleteQueuedAgentInputRequest](nil),
	leapmuxv1connect.WorkerAgentInputServiceSteerQueuedAgentInputProcedure:      guestAgent[leapmuxv1.SteerQueuedAgentInputRequest](nil),
	leapmuxv1connect.WorkerAgentInputServiceRetryQueuedAgentInputProcedure:      guestAgent[leapmuxv1.RetryQueuedAgentInputRequest](nil),
	leapmuxv1connect.WorkerAgentInputServiceMoveQueuedAgentInputProcedure:       guestAgent[leapmuxv1.MoveQueuedAgentInputRequest](nil),
	leapmuxv1connect.WorkerAgentInputServicePreemptQueuedAgentInputProcedure:    guestAgent[leapmuxv1.PreemptQueuedAgentInputRequest](nil),
	leapmuxv1connect.WorkerAgentInputServiceSetAgentInputQueuePausedProcedure:   guestAgent[leapmuxv1.SetAgentInputQueuePausedRequest](nil),

	// The streams name no agent here, because each one filters what it carries:
	// watchSession.apply on every revision, and guestEvents on every event.
	leapmuxv1connect.WorkerWatchServiceWatchEventsProcedure:                guestStream[leapmuxv1.WatchEventsRequest](),
	leapmuxv1connect.WorkerPrivateServiceWatchWorkerPrivateEventsProcedure: guestStream[leapmuxv1.WatchWorkerPrivateEventsRequest](),
}

// guestAgent is the rule of a request that names one agent. A nil allowed admits
// every such request.
func guestAgent[T any, PT agentScopedRequest[T]](allowed func(PT) bool) guestRule {
	return func(payload []byte) ([]string, bool) {
		var msg T
		req := PT(&msg)
		if proto.Unmarshal(payload, req) != nil || allowed != nil && !allowed(req) {
			return nil, false
		}
		return []string{req.GetAgentId()}, true
	}
}

func guestStream[T any, PT decodedRequest[T]]() guestRule {
	return func(payload []byte) ([]string, bool) {
		var msg T
		return nil, proto.Unmarshal(payload, PT(&msg)) == nil
	}
}

func guestListsAgents(payload []byte) ([]string, bool) {
	var req leapmuxv1.ListAgentsRequest
	if proto.Unmarshal(payload, &req) != nil || len(req.GetTabIds()) == 0 || len(req.GetSpawnedByAgentIds()) != 0 {
		return nil, false
	}
	return req.GetTabIds(), true
}

// A native answer can hold anything that the provider's protocol offers, a change
// of the permissions included.
func guestMayAnswer(req *leapmuxv1.AnswerControlRequest) bool {
	return req.GetNativeResponse() == nil && guestMayDecide(req.GetDecision())
}

func guestMayAnswerGroup(req *leapmuxv1.AnswerControlGroupRequest) bool {
	for _, item := range req.GetItems() {
		if !guestMayDecide(item.GetDecision()) {
			return false
		}
	}
	return true
}

func guestMayDecide(decision *leapmuxv1.ControlDecision) bool {
	return decision.GetPlan().GetPermissionMode() == ""
}

// A scheduled message would still go out after the owner removed the guest.
func guestMayEnqueue(req *leapmuxv1.EnqueueAgentInputRequest) bool {
	return req.GetKind() == leapmuxv1.AgentInputKind_AGENT_INPUT_KIND_USER_MESSAGE && req.GetScheduledAt() == ""
}

func guestMayUpdateInput(req *leapmuxv1.UpdateQueuedAgentInputRequest) bool {
	return req.GetScheduledAt() == ""
}

// guestEditKeepsSchedule reports whether a guest's edit would leave the guest's text
// in a slot that the owner scheduled. Only the stored item shows this. The expected
// version in the request refuses an edit whose schedule changes after this read.
func (svc *Service) guestEditKeepsSchedule(ctx context.Context, caller channel.Caller, req *leapmuxv1.UpdateQueuedAgentInputRequest) (bool, error) {
	if req.ScheduledAt != nil || callerIsWorkerOwner(svc, caller.UserID) {
		return false, nil
	}
	snapshot, _, err := svc.InputQueue.GetItem(ctx, req.GetAgentId(), req.GetInputId())
	return slices.ContainsFunc(snapshot.Items, func(item inputqueue.SnapshotItem) bool {
		return item.ID == req.GetInputId() && item.ScheduledAt != nil
	}), err
}

// guestRefusal returns the refusal for a guest's call, or nil when the call stays
// inside the chats shared with that guest. Every refusal reads the same, so a guest
// cannot tell a chat that is not shared from one that does not exist.
func guestRefusal(ctx context.Context, svc *Service, caller channel.Caller, procedure string, payload []byte) *channelwire.RPCError {
	refusal := &channelwire.RPCError{Code: int32(codes.PermissionDenied), Message: workerOwnerDenial}
	rule, listed := guestRules[procedure]
	if !listed || len(caller.SharedAgents) == 0 {
		return refusal
	}
	agentIDs, ok := rule(payload)
	if !ok {
		return refusal
	}
	for _, agentID := range agentIDs {
		if !svc.guestReaches(ctx, caller, agentID) {
			return refusal
		}
	}
	return nil
}

// guestReaches reports whether agentID is a chat shared with the guest, or a
// subagent of one. An agent that a shared one merely opened is a root of its own.
//
// It does not use rootAgentIDFor, which answers a failed lookup with the id it got.
func (svc *Service) guestReaches(ctx context.Context, caller channel.Caller, agentID string) bool {
	rootID, err := svc.Queries.GetRootAgentID(ctx, agentID)
	return err == nil && caller.IsSharedAgent(rootID)
}

// partitionForGuest splits the agents of a WatchEvents revision into those that the
// guest reaches and a FORBIDDEN rejection for each other one. An error means that a
// lookup failed, which says nothing about what is shared.
func (svc *Service) partitionForGuest(ctx context.Context, caller channel.Caller, requested []*leapmuxv1.WatchAgentEntry) ([]*leapmuxv1.WatchAgentEntry, []*leapmuxv1.WatchRejection, error) {
	var allowed []*leapmuxv1.WatchAgentEntry
	var denied []*leapmuxv1.WatchRejection
	for _, entry := range requested {
		rootID, err := svc.Queries.GetRootAgentID(ctx, entry.GetAgentId())
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, nil, err
		}
		if err == nil && caller.IsSharedAgent(rootID) {
			allowed = append(allowed, entry)
			continue
		}
		denied = append(denied, &leapmuxv1.WatchRejection{
			EntityId: entry.GetAgentId(),
			Reason:   leapmuxv1.WatchRejectionReason_WATCH_REJECTION_REASON_FORBIDDEN,
		})
	}
	return allowed, denied, nil
}

// redactAgentsForGuest removes what redactStateForGuest removes from the live state.
func redactAgentsForGuest(agents []*leapmuxv1.AgentInfo) {
	for _, info := range agents {
		info.ResumeHandle, info.SpawnedByAgentId, info.ForkedFromAgentId = "", "", ""
	}
}

// guestEvents filters one WatchWorkerPrivateEvents stream of a guest. Its roots
// belong to the one goroutine that sends the stream.
type guestEvents struct {
	svc    *Service
	caller channel.Caller
	// roots remembers the root of each agent, so the removal of an agent whose row
	// is gone still reaches the guest. It never holds a failed lookup.
	roots map[string]string
}

func newGuestEvents(svc *Service, caller channel.Caller) *guestEvents {
	return &guestEvents{svc: svc, caller: caller, roots: make(map[string]string)}
}

// limitRequest replaces the domains that the guest asked for, and keeps its client id
// apart from the ids of the owner, whose stream it joins.
func (g *guestEvents) limitRequest(r *leapmuxv1.WatchWorkerPrivateEventsRequest) {
	r.ClientId = "guest:" + g.caller.UserID.String() + ":" + r.GetClientId()
	r.Domains = []leapmuxv1.WorkerStateDomain{
		leapmuxv1.WorkerStateDomain_WORKER_STATE_DOMAIN_AGENTS,
		leapmuxv1.WorkerStateDomain_WORKER_STATE_DOMAIN_CONTROLS,
	}
}

// guestEventAgent returns the agent of an event whose kind a guest may receive. Every
// other kind answers false, a kind that a later version adds included.
func guestEventAgent(evt *leapmuxv1.WorkerPrivateEvent) (agentID string, ok bool) {
	switch update := evt.GetStateUpdate().GetUpdate().(type) {
	case *leapmuxv1.WorkerStateUpdate_AgentState:
		return update.AgentState.GetAgentId(), true
	case *leapmuxv1.WorkerStateUpdate_AgentRemoved:
		return update.AgentRemoved.GetAgentId(), true
	case *leapmuxv1.WorkerStateUpdate_AgentControls:
		return update.AgentControls.GetAgentId(), true
	case *leapmuxv1.WorkerStateUpdate_AgentInputQueueRevision:
		return update.AgentInputQueueRevision.GetAgentId(), true
	}
	switch command := evt.GetCommand().GetCommand().(type) {
	case *leapmuxv1.WorkerLiveCommand_AgentTurnEnd:
		return command.AgentTurnEnd.GetAgentId(), true
	case *leapmuxv1.WorkerLiveCommand_AgentInputReplyChanged:
		return command.AgentInputReplyChanged.GetAgentId(), true
	}
	return "", false
}

// forGuest returns the event to send, or nil for one that the guest must not see.
func (g *guestEvents) forGuest(ctx context.Context, evt *leapmuxv1.WorkerPrivateEvent) *leapmuxv1.WorkerPrivateEvent {
	if evt.GetStateUpdate().GetBootstrapComplete() != nil {
		return evt
	}
	agentID, ok := guestEventAgent(evt)
	if !ok || !g.reaches(ctx, agentID) {
		return nil
	}
	return redactStateForGuest(evt)
}

func (g *guestEvents) reaches(ctx context.Context, agentID string) bool {
	rootID, known := g.roots[agentID]
	if !known {
		var err error
		if rootID, err = g.svc.Queries.GetRootAgentID(ctx, agentID); err != nil {
			return false
		}
		g.roots[agentID] = rootID
	}
	return g.caller.IsSharedAgent(rootID)
}

// redactStateForGuest removes the ids of other chats and the path of the provider's
// session file. It works on a clone, because all subscribers share the event.
func redactStateForGuest(evt *leapmuxv1.WorkerPrivateEvent) *leapmuxv1.WorkerPrivateEvent {
	if evt.GetStateUpdate().GetAgentState() == nil {
		return evt
	}
	evt = proto.CloneOf(evt)
	level := evt.GetStateUpdate().GetAgentState()
	level.ResumeHandle, level.SpawnedByAgentId, level.ForkedFromAgentId = "", "", ""
	return evt
}

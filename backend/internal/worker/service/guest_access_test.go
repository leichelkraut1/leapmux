package service

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	leapmuxv1 "github.com/leapmux/leapmux/generated/proto/leapmux/v1"
	leapmuxv1connect "github.com/leapmux/leapmux/generated/proto/leapmux/v1/leapmuxv1connect"
	"github.com/leapmux/leapmux/internal/authscope"
	"github.com/leapmux/leapmux/internal/util/userid"
	"github.com/leapmux/leapmux/internal/worker/channel"
	db "github.com/leapmux/leapmux/internal/worker/generated/db"
	"github.com/leapmux/leapmux/internal/worker/inputqueue"
)

// The agents that setupGuestTest seeds. Only guestSharedChat is shared.
const (
	guestSharedChat = "shared-chat"
	guestSubagent   = "shared-subagent"
	guestSpawned    = "spawned-by-shared"
	guestOtherChat  = "other-chat"
	guestMissing    = "missing-chat"
)

// guestProcedures restates the allow-list, so that a new entry of guestRules is a
// decision that a reviewer sees twice.
var guestProcedures = []string{
	leapmuxv1connect.WorkerAgentServiceListAgentsProcedure,
	leapmuxv1connect.WorkerAgentServiceListAgentMessagesProcedure,
	leapmuxv1connect.WorkerAgentServiceGetAgentMessagesProcedure,
	leapmuxv1connect.WorkerAgentServiceReconcileAgentMessagesProcedure,
	leapmuxv1connect.WorkerAgentServiceGetAgentSpanMessagesProcedure,
	leapmuxv1connect.WorkerAgentServiceListLandmarksProcedure,
	leapmuxv1connect.WorkerAgentServiceGetAgentReadPositionProcedure,
	leapmuxv1connect.WorkerAgentServiceListControlRequestsProcedure,
	leapmuxv1connect.WorkerAgentServiceInterruptAgentProcedure,
	leapmuxv1connect.WorkerAgentServiceRetryAgentTurnProcedure,
	leapmuxv1connect.WorkerAgentServiceRecordControlResponseProcedure,
	leapmuxv1connect.WorkerAgentServiceRespondAgentStartupPromptProcedure,
	leapmuxv1connect.WorkerAgentServiceApproveAutoReviewDenialProcedure,
	leapmuxv1connect.WorkerAgentServiceAnswerControlProcedure,
	leapmuxv1connect.WorkerAgentServiceAnswerControlGroupProcedure,
	leapmuxv1connect.WorkerAgentInputServiceListAgentInputQueueProcedure,
	leapmuxv1connect.WorkerAgentInputServiceGetQueuedAgentInputProcedure,
	leapmuxv1connect.WorkerAgentInputServiceBeginQueuedAgentInputEditProcedure,
	leapmuxv1connect.WorkerAgentInputServiceCancelQueuedAgentInputEditProcedure,
	leapmuxv1connect.WorkerAgentInputServiceDeleteQueuedAgentInputProcedure,
	leapmuxv1connect.WorkerAgentInputServiceSteerQueuedAgentInputProcedure,
	leapmuxv1connect.WorkerAgentInputServiceRetryQueuedAgentInputProcedure,
	leapmuxv1connect.WorkerAgentInputServiceMoveQueuedAgentInputProcedure,
	leapmuxv1connect.WorkerAgentInputServicePreemptQueuedAgentInputProcedure,
	leapmuxv1connect.WorkerAgentInputServiceSetAgentInputQueuePausedProcedure,
	leapmuxv1connect.WorkerAgentInputServiceEnqueueAgentInputProcedure,
	leapmuxv1connect.WorkerAgentInputServiceUpdateQueuedAgentInputProcedure,
	leapmuxv1connect.WorkerWatchServiceWatchEventsProcedure,
	leapmuxv1connect.WorkerPrivateServiceWatchWorkerPrivateEventsProcedure,
}

func isGuestStream(procedure string) bool {
	return procedure == leapmuxv1connect.WorkerWatchServiceWatchEventsProcedure ||
		procedure == leapmuxv1connect.WorkerPrivateServiceWatchWorkerPrivateEventsProcedure
}

func setupGuestTest(t *testing.T) (*Service, *testServiceDispatcher) {
	t.Helper()
	svc, d, _ := setupTestService(t)
	seedAgent(t, svc, guestSharedChat)
	seedAgent(t, svc, guestOtherChat)
	require.NoError(t, svc.Queries.CreateChildAgent(t.Context(), db.CreateChildAgentParams{
		ID: guestSubagent, ParentAgentID: sql.NullString{String: guestSharedChat, Valid: true},
		WorkingDir: t.TempDir(), AgentProvider: leapmuxv1.AgentProvider_AGENT_PROVIDER_CLAUDE_CODE,
	}))
	require.NoError(t, svc.Queries.CreateAgent(t.Context(), db.CreateAgentParams{
		ID: guestSpawned, WorkingDir: t.TempDir(), AgentProvider: leapmuxv1.AgentProvider_AGENT_PROVIDER_CLAUDE_CODE,
		OpenedByAgents:    channel.CallingAgents{{ID: guestSharedChat, Provider: leapmuxv1.AgentProvider_AGENT_PROVIDER_CLAUDE_CODE}},
		ForkedFromAgentID: guestOtherChat,
	}))
	return svc, d
}

// guestWith is a guest whose grant holds every scope, so that a refusal can only come
// from the guest gate.
func guestWith(shared ...string) channel.Caller {
	caller := channel.NewCaller(userid.MustNew("guest-1"), authscope.UnscopedGrant())
	caller.SharedAgents = shared
	return caller
}

// scopedGuest holds the grant that the Hub sends for a guest.
func scopedGuest(shared ...string) channel.Caller {
	caller := channel.NewCaller(userid.MustNew("guest-1"), mustScopes("worker:read agent:read agent:write"))
	caller.SharedAgents = shared
	return caller
}

// requestNaming builds the request of a procedure with every field that can name an
// agent set to agentID, so that a procedure added later is covered as well.
func requestNaming(t *testing.T, procedure, agentID string) []byte {
	t.Helper()
	name := protoreflect.FullName(strings.ReplaceAll(strings.TrimPrefix(procedure, "/"), "/", "."))
	descriptor, err := protoregistry.GlobalFiles.FindDescriptorByName(name)
	require.NoError(t, err)
	messageType, err := protoregistry.GlobalTypes.FindMessageByName(descriptor.(protoreflect.MethodDescriptor).Input().FullName())
	require.NoError(t, err)
	msg := messageType.New()
	setAgentFields(msg, agentID)
	if enqueue, ok := msg.Interface().(*leapmuxv1.EnqueueAgentInputRequest); ok {
		enqueue.Kind = leapmuxv1.AgentInputKind_AGENT_INPUT_KIND_USER_MESSAGE
	}
	payload, err := proto.Marshal(msg.Interface())
	require.NoError(t, err)
	return payload
}

func setAgentFields(msg protoreflect.Message, agentID string) {
	fields := msg.Descriptor().Fields()
	for i := range fields.Len() {
		field := fields.Get(i)
		value := protoreflect.ValueOfString(agentID)
		switch field.Name() {
		case "agent_id", "tab_id":
			if !field.IsList() {
				msg.Set(field, value)
			}
		case "agent_ids", "tab_ids":
			msg.Mutable(field).List().Append(value)
		case "tab":
			if field.Kind() == protoreflect.MessageKind && !field.IsList() {
				msg.Set(field, protoreflect.ValueOfMessage(agentTabIdent(agentID).ProtoReflect()))
			}
		}
	}
}

func requireGuestRefused(t *testing.T, d testRPCDispatcher, caller channel.Caller, procedure string, payload []byte) {
	t.Helper()
	w := newTestWriter()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dispatchTestRequest(d, ctx, caller, &leapmuxv1.InnerRpcRequest{Method: procedure, Payload: payload}, w)
	rejected := w.rejections()
	require.Len(t, rejected, 1, "a guest must be refused")
	assert.Equal(t, codePermissionDenied, rejected[0].code)
	assert.Equal(t, workerOwnerDenial, rejected[0].message, "every refusal reads the same")
	assert.Empty(t, w.responsesSnapshot(), "a refused call must return no data")
}

func TestGuestRulesAreExactlyTheAllowList(t *testing.T) {
	t.Parallel()
	listed := make([]string, 0, len(guestRules))
	for procedure := range guestRules {
		listed = append(listed, procedure)
	}
	assert.ElementsMatch(t, guestProcedures, listed)
	assert.Len(t, listed, 29)
}

func TestGuestIsRefusedEverythingOutsideTheTableAndEveryUnsharedChat(t *testing.T) {
	t.Parallel()
	svc, d := setupGuestTest(t)
	gates := registerAllWithGuards(channel.NewDispatcher(), svc)
	require.NotEmpty(t, gates)

	for procedure, gate := range gates {
		if gate == gateNone {
			assert.Equal(t, leapmuxv1connect.WorkerSystemServicePingProcedure, procedure, "only the liveness probe has no gate")
			continue
		}
		t.Run(procedure, func(t *testing.T) {
			guest := guestWith(guestSharedChat)
			// A guest with no chat gets nothing, the streams included.
			requireGuestRefused(t, d, guestWith(), procedure, requestNaming(t, procedure, guestSharedChat))
			requireGuestRefused(t, d, guest, procedure, []byte{0xff})

			if !slices.Contains(guestProcedures, procedure) {
				requireGuestRefused(t, d, guest, procedure, nil)
				requireGuestRefused(t, d, guest, procedure, requestNaming(t, procedure, guestSharedChat))
				return
			}
			if !isGuestStream(procedure) {
				requireGuestRefused(t, d, guest, procedure, nil)
				for _, agentID := range []string{guestOtherChat, guestSpawned, guestMissing} {
					requireGuestRefused(t, d, guest, procedure, requestNaming(t, procedure, agentID))
				}
			}
			// The gate admits the same request for a shared chat and for its subagent.
			for _, agentID := range []string{guestSharedChat, guestSubagent} {
				assert.Nil(t, guestRefusal(t.Context(), svc, guest, procedure, requestNaming(t, procedure, agentID)))
			}
		})
	}
}

// A shared agent that the Hub named by a subagent's id opens nothing: only a root is a
// chat. And a lookup that fails refuses, although the id itself is shared.
func TestGuestReachesOnlyThroughAResolvedRoot(t *testing.T) {
	t.Parallel()
	svc, _ := setupGuestTest(t)
	assert.True(t, svc.guestReaches(t.Context(), guestWith(guestSharedChat), guestSubagent))
	assert.False(t, svc.guestReaches(t.Context(), guestWith(guestSharedChat), guestSpawned))
	assert.False(t, svc.guestReaches(t.Context(), guestWith(guestSubagent), guestSubagent))
	assert.False(t, svc.guestReaches(t.Context(), guestWith(guestMissing), guestMissing))
	assert.False(t, svc.guestReaches(t.Context(), guestWith(""), ""))

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	assert.False(t, svc.guestReaches(canceled, guestWith(guestSharedChat), guestSharedChat))
}

func TestGuestListAgents(t *testing.T) {
	t.Parallel()
	svc, d := setupGuestTest(t)
	const procedure = leapmuxv1connect.WorkerAgentServiceListAgentsProcedure
	for name, req := range map[string]*leapmuxv1.ListAgentsRequest{
		"no tab":                  {},
		"one unshared tab of two": {TabIds: []string{guestSharedChat, guestOtherChat}},
		"an empty tab id":         {TabIds: []string{guestSharedChat, ""}},
		"opened agents":           {TabIds: []string{guestSharedChat}, SpawnedByAgentIds: []string{guestSharedChat}},
		"opened agents alone":     {SpawnedByAgentIds: []string{guestSharedChat}},
	} {
		payload, err := proto.Marshal(req)
		require.NoError(t, err)
		t.Run(name, func(t *testing.T) { requireGuestRefused(t, d, scopedGuest(guestSharedChat), procedure, payload) })
	}

	// The provenance ids name chats that are not shared.
	require.NoError(t, svc.Queries.UpdateAgentSessionHandle(t.Context(), db.UpdateAgentSessionHandleParams{ID: guestSpawned, ResumeHandle: "session-file"}))
	for _, lineageOnly := range []bool{false, true} {
		payload, err := proto.Marshal(&leapmuxv1.ListAgentsRequest{TabIds: []string{guestSpawned}, LineageOnly: lineageOnly, IncludeDescendants: true})
		require.NoError(t, err)
		list := func(caller channel.Caller) *leapmuxv1.AgentInfo {
			w := newTestWriter()
			dispatchTestRequest(d, t.Context(), caller, &leapmuxv1.InnerRpcRequest{Method: procedure, Payload: payload}, w)
			require.Empty(t, w.rejections())
			response := decodeResponse(t, w, &leapmuxv1.ListAgentsResponse{})
			require.Len(t, response.GetAgents(), 1)
			return response.GetAgents()[0]
		}
		owned := list(channel.LocalAgentCaller(userid.MustNew("user-1")))
		assert.Equal(t, guestSharedChat, owned.GetSpawnedByAgentId(), "the owner still sees the provenance")
		seen := list(scopedGuest(guestSpawned))
		assert.Equal(t, guestSpawned, seen.GetId())
		assert.Empty(t, seen.GetSpawnedByAgentId())
		assert.Empty(t, seen.GetForkedFromAgentId())
		assert.Empty(t, seen.GetResumeHandle())
	}
}

func TestGuestCannotWidenPermissionsThroughAnAnswer(t *testing.T) {
	t.Parallel()
	svc, d := setupGuestTest(t)
	guest := scopedGuest(guestSharedChat)
	plan := func(mode string) *leapmuxv1.ControlDecision {
		return &leapmuxv1.ControlDecision{Kind: &leapmuxv1.ControlDecision_Plan{Plan: &leapmuxv1.PlanDecision{Approve: true, PermissionMode: mode}}}
	}
	group := func(modes ...string) *leapmuxv1.AnswerControlGroupRequest {
		req := &leapmuxv1.AnswerControlGroupRequest{AgentId: guestSharedChat}
		for _, mode := range modes {
			req.Items = append(req.Items, &leapmuxv1.AnswerControlGroupItem{RequestId: "request", ClaimToken: "claim", Decision: plan(mode)})
		}
		return req
	}
	const one, many = leapmuxv1connect.WorkerAgentServiceAnswerControlProcedure, leapmuxv1connect.WorkerAgentServiceAnswerControlGroupProcedure
	for _, tc := range []struct {
		name, procedure string
		req             proto.Message
		allowed         bool
	}{
		{"a plain approval", one, &leapmuxv1.AnswerControlRequest{AgentId: guestSharedChat, Decision: plan("")}, true},
		{"a permission mode", one, &leapmuxv1.AnswerControlRequest{AgentId: guestSharedChat, Decision: plan("acceptEdits")}, false},
		{"a native answer", one, &leapmuxv1.AnswerControlRequest{AgentId: guestSharedChat, NativeResponse: &leapmuxv1.NativeControlAnswer{}}, false},
		{"a plain group", many, group("", ""), true},
		{"a permission mode in a group of one", many, group("acceptEdits"), false},
		{"a permission mode second in a group", many, group("", "acceptEdits"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload, err := proto.Marshal(tc.req)
			require.NoError(t, err)
			if tc.allowed {
				assert.Nil(t, guestRefusal(t.Context(), svc, guest, tc.procedure, payload))
				return
			}
			requireGuestRefused(t, d, guest, tc.procedure, payload)
		})
	}
}

func TestGuestSendsOnlyImmediateUserMessages(t *testing.T) {
	t.Parallel()
	svc, d := setupGuestTest(t)
	guest := scopedGuest(guestSharedChat)
	const enqueue, update = leapmuxv1connect.WorkerAgentInputServiceEnqueueAgentInputProcedure, leapmuxv1connect.WorkerAgentInputServiceUpdateQueuedAgentInputProcedure
	check := func(name, procedure string, req proto.Message, allowed bool) {
		t.Run(name, func(t *testing.T) {
			payload, err := proto.Marshal(req)
			require.NoError(t, err)
			if allowed {
				assert.Nil(t, guestRefusal(t.Context(), svc, guest, procedure, payload))
				return
			}
			requireGuestRefused(t, d, guest, procedure, payload)
		})
	}
	const later = "2099-01-01T00:00:00Z"
	for value, name := range leapmuxv1.AgentInputKind_name {
		kind := leapmuxv1.AgentInputKind(value)
		check(name, enqueue, &leapmuxv1.EnqueueAgentInputRequest{AgentId: guestSharedChat, Kind: kind, Text: "hello"},
			kind == leapmuxv1.AgentInputKind_AGENT_INPUT_KIND_USER_MESSAGE)
	}
	check("a scheduled message", enqueue, &leapmuxv1.EnqueueAgentInputRequest{
		AgentId: guestSharedChat, Kind: leapmuxv1.AgentInputKind_AGENT_INPUT_KIND_USER_MESSAGE, ScheduledAt: later,
	}, false)
	check("an edit that sets a schedule", update, &leapmuxv1.UpdateQueuedAgentInputRequest{AgentId: guestSharedChat, ScheduledAt: new(later)}, false)
	check("an edit that clears the schedule", update, &leapmuxv1.UpdateQueuedAgentInputRequest{AgentId: guestSharedChat, ScheduledAt: new("")}, true)
	check("an edit that keeps the schedule", update, &leapmuxv1.UpdateQueuedAgentInputRequest{AgentId: guestSharedChat}, true)
}

// The guest's text would otherwise go out in the owner's slot, after the owner removed
// the guest.
func TestGuestCannotRewriteAScheduledMessage(t *testing.T) {
	t.Parallel()
	svc, d := setupGuestTest(t)
	guest, owner := scopedGuest(guestSharedChat), channel.LocalAgentCaller(svc.RegisteredBy())
	later := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	edit := func(caller channel.Caller, inputID, text string) *testResponseWriter {
		call := func(procedure string, req proto.Message) *testResponseWriter {
			payload, err := proto.Marshal(req)
			require.NoError(t, err)
			w := newTestWriter()
			dispatchTestRequest(d, t.Context(), caller, &leapmuxv1.InnerRpcRequest{Method: procedure, Payload: payload}, w)
			return w
		}
		begun := call(leapmuxv1connect.WorkerAgentInputServiceBeginQueuedAgentInputEditProcedure, &leapmuxv1.BeginQueuedAgentInputEditRequest{
			AgentId: guestSharedChat, InputId: inputID, ClientId: "editor", Takeover: true,
		})
		require.Empty(t, begun.rejections())
		var version uint64
		for _, item := range decodeResponse(t, begun, &leapmuxv1.BeginQueuedAgentInputEditResponse{}).GetSnapshot().GetItems() {
			if item.GetId() == inputID {
				version = item.GetVersion()
			}
		}
		return call(leapmuxv1connect.WorkerAgentInputServiceUpdateQueuedAgentInputProcedure, &leapmuxv1.UpdateQueuedAgentInputRequest{
			AgentId: guestSharedChat, InputId: inputID, ClientId: "editor", ExpectedVersion: version, Text: text,
		})
	}
	stored := func(inputID string) string {
		_, text, err := svc.InputQueue.GetItem(t.Context(), guestSharedChat, inputID)
		require.NoError(t, err)
		return text
	}
	_, err := svc.InputQueue.SetPaused(t.Context(), guestSharedChat, true)
	require.NoError(t, err)
	for inputID, at := range map[string]*time.Time{"scheduled": &later, "immediate": nil} {
		_, err := svc.InputQueue.Enqueue(t.Context(), inputqueue.NewItem{
			AgentID: guestSharedChat, ID: inputID, Text: "owner text", Kind: leapmuxv1.AgentInputKind_AGENT_INPUT_KIND_USER_MESSAGE, ScheduledAt: at,
		})
		require.NoError(t, err)
	}

	refused := edit(guest, "scheduled", "guest text").rejections()
	require.Len(t, refused, 1)
	assert.Equal(t, codePermissionDenied, refused[0].code)
	assert.Equal(t, "owner text", stored("scheduled"))
	assert.Empty(t, edit(guest, "immediate", "guest text").rejections())
	assert.Equal(t, "guest text", stored("immediate"))
	assert.Empty(t, edit(owner, "scheduled", "new owner text").rejections())
	assert.Equal(t, "new owner text", stored("scheduled"))
}

// rootLookupFailureDBTX fails the root lookup while failing is set.
type rootLookupFailureDBTX struct {
	db.DBTX
	failing atomic.Bool
}

func (store *rootLookupFailureDBTX) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if store.failing.Load() && strings.HasPrefix(query, "-- name: GetRootAgentID ") {
		return store.DBTX.QueryRowContext(ctx, "SELECT nonexistent_column")
	}
	return store.DBTX.QueryRowContext(ctx, query, args...)
}

// FORBIDDEN is final for the client, so one database error must not read as "not
// shared", and must not end the live chat.
func TestGuestWatchEventsSurvivesAFailedLookup(t *testing.T) {
	t.Parallel()
	svc, d := setupGuestTest(t)
	store := &rootLookupFailureDBTX{DBTX: svc.DB}
	svc.Queries = db.New(store)
	revision := func(updateID uint64, ids ...string) []byte {
		req := &leapmuxv1.WatchEventsRequest{UpdateId: updateID}
		for _, id := range ids {
			req.Agents = append(req.Agents, &leapmuxv1.WatchAgentEntry{AgentId: id, ReplayId: 1})
		}
		payload, err := proto.Marshal(req)
		require.NoError(t, err)
		return payload
	}
	w := newTestWriter()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dispatchTestRequest(d, ctx, scopedGuest(guestSharedChat), &leapmuxv1.InnerRpcRequest{
		Method: leapmuxv1connect.WorkerWatchServiceWatchEventsProcedure, Payload: revision(1, guestSharedChat),
	}, w)
	waitWatchUpdateAckWhere(t, w, func(ack *leapmuxv1.WatchUpdateAck) bool { return ack.GetUpdateId() == 1 })

	store.failing.Store(true)
	w.deliverStreamRequest(revision(2, guestSharedChat, guestOtherChat), false)
	ack := waitWatchUpdateAckWhere(t, w, func(ack *leapmuxv1.WatchUpdateAck) bool { return ack.GetUpdateId() == 2 })
	require.Len(t, ack.GetRejectedAgents(), 2)
	for _, rejection := range ack.GetRejectedAgents() {
		assert.Equal(t, leapmuxv1.WatchRejectionReason_WATCH_REJECTION_REASON_LOOKUP_FAILED, rejection.GetReason())
	}
	assert.Equal(t, 1, svc.Watchers.agents.count(guestSharedChat), "the checked chat stays live")
	assert.Zero(t, svc.Watchers.agents.count(guestOtherChat))

	store.failing.Store(false)
	w.deliverStreamRequest(revision(3, guestSharedChat, guestOtherChat), false)
	ack = waitWatchUpdateAckWhere(t, w, func(ack *leapmuxv1.WatchUpdateAck) bool { return ack.GetUpdateId() == 3 })
	require.Len(t, ack.GetRejectedAgents(), 1)
	assert.Equal(t, guestOtherChat, ack.GetRejectedAgents()[0].GetEntityId())
	assert.Equal(t, leapmuxv1.WatchRejectionReason_WATCH_REJECTION_REASON_FORBIDDEN, ack.GetRejectedAgents()[0].GetReason())
}

func TestGuestWatchEventsIsFilteredOnEveryRevision(t *testing.T) {
	t.Parallel()
	svc, d := setupGuestTest(t)
	seedTerminal(t, svc, "term-1")
	w := newTestWriter()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entry := func(id string) *leapmuxv1.WatchAgentEntry {
		return &leapmuxv1.WatchAgentEntry{AgentId: id, ReplayId: 1}
	}
	first, err := proto.Marshal(&leapmuxv1.WatchEventsRequest{UpdateId: 1, Agents: []*leapmuxv1.WatchAgentEntry{entry(guestSharedChat)}})
	require.NoError(t, err)
	dispatchTestRequest(d, ctx, guestWith(guestSharedChat), &leapmuxv1.InnerRpcRequest{
		Method: leapmuxv1connect.WorkerWatchServiceWatchEventsProcedure, Payload: first,
	}, w)
	ack := waitWatchUpdateAckWhere(t, w, func(ack *leapmuxv1.WatchUpdateAck) bool { return ack.GetUpdateId() == 1 })
	assert.Empty(t, ack.GetRejectedAgents())

	second, err := proto.Marshal(&leapmuxv1.WatchEventsRequest{
		UpdateId: 2,
		Agents: []*leapmuxv1.WatchAgentEntry{
			entry(guestSharedChat), entry(guestOtherChat), entry(guestSubagent), entry(guestSpawned), entry(guestMissing),
		},
		Terminals: []*leapmuxv1.WatchTerminalEntry{{TerminalId: "term-1"}},
	})
	require.NoError(t, err)
	w.deliverStreamRequest(second, false)
	ack = waitWatchUpdateAckWhere(t, w, func(ack *leapmuxv1.WatchUpdateAck) bool { return ack.GetUpdateId() == 2 })
	rejected := make([]string, 0, 3)
	for _, rejection := range ack.GetRejectedAgents() {
		rejected = append(rejected, rejection.GetEntityId())
		assert.Equal(t, leapmuxv1.WatchRejectionReason_WATCH_REJECTION_REASON_FORBIDDEN, rejection.GetReason())
	}
	assert.ElementsMatch(t, []string{guestOtherChat, guestSpawned, guestMissing}, rejected)
	require.Len(t, ack.GetRejectedTerminals(), 1)
	assert.Equal(t, leapmuxv1.WatchRejectionReason_WATCH_REJECTION_REASON_FORBIDDEN, ack.GetRejectedTerminals()[0].GetReason())
	watched := make([]string, 0, 2)
	for _, state := range ack.GetAgentStates() {
		watched = append(watched, state.GetAgentId())
	}
	assert.ElementsMatch(t, []string{guestSharedChat, guestSubagent}, watched)

	// Nothing is registered for the refused chats, so nothing can be sent for them.
	for _, id := range []string{guestOtherChat, guestSpawned, guestMissing} {
		assert.Zero(t, svc.Watchers.agents.count(id))
	}
	assert.Zero(t, svc.Watchers.terminals.count("term-1"))
	assert.Equal(t, 1, svc.Watchers.agents.count(guestSharedChat))
	for _, frame := range w.streamsSnapshot() {
		var event leapmuxv1.WatchEventsResponse
		require.NoError(t, proto.Unmarshal(frame.GetPayload(), &event))
		if agentEvent := event.GetAgentEvent(); agentEvent != nil {
			assert.Contains(t, []string{guestSharedChat, guestSubagent}, agentEvent.GetAgentId())
		}
	}
}

// guestEventKinds calls visit with one event of every kind that the stream can carry,
// each naming agentID wherever its message has a field for it.
func guestEventKinds(agentID string, visit func(kind protoreflect.Name, evt *leapmuxv1.WorkerPrivateEvent)) {
	build := func(target protoreflect.Message, field protoreflect.FieldDescriptor) {
		payload := target.NewField(field)
		setAgentFields(payload.Message(), agentID)
		target.Set(field, payload)
	}
	updates := (&leapmuxv1.WorkerStateUpdate{}).ProtoReflect().Descriptor().Oneofs().ByName("update").Fields()
	for i := range updates.Len() {
		update := &leapmuxv1.WorkerStateUpdate{}
		build(update.ProtoReflect(), updates.Get(i))
		visit(updates.Get(i).Name(), wrapStateUpdate(update))
	}
	commands := (&leapmuxv1.WorkerLiveCommand{}).ProtoReflect().Descriptor().Oneofs().ByName("command").Fields()
	for i := range commands.Len() {
		command := &leapmuxv1.WorkerLiveCommand{}
		build(command.ProtoReflect(), commands.Get(i))
		visit(commands.Get(i).Name(), wrapLiveCommand(command))
	}
}

func TestGuestReceivesOnlyTheListedEventKinds(t *testing.T) {
	t.Parallel()
	svc, _ := setupGuestTest(t)
	allowed := []protoreflect.Name{
		"agent_state", "agent_removed", "agent_controls", "agent_input_queue_revision", "agent_turn_end", "agent_input_reply_changed",
	}
	for agentID, shared := range map[string]bool{
		guestSharedChat: true, guestSubagent: true, guestOtherChat: false, guestSpawned: false, guestMissing: false, "": false,
	} {
		var passed []protoreflect.Name
		stream := newGuestEvents(svc, guestWith(guestSharedChat))
		guestEventKinds(agentID, func(kind protoreflect.Name, evt *leapmuxv1.WorkerPrivateEvent) {
			sent := stream.forGuest(t.Context(), evt)
			if kind == "bootstrap_complete" {
				assert.NotNil(t, sent)
				return
			}
			_, listed := guestEventAgent(evt)
			assert.Equal(t, slices.Contains(allowed, kind), listed, "%s before the buffer", kind)
			if sent != nil {
				passed = append(passed, kind)
			}
		})
		if shared {
			assert.ElementsMatch(t, allowed, passed, "agent %q", agentID)
		} else {
			assert.Empty(t, passed, "agent %q", agentID)
		}
	}
	assert.Nil(t, newGuestEvents(svc, guestWith(guestSharedChat)).forGuest(t.Context(), &leapmuxv1.WorkerPrivateEvent{}))
}

func TestGuestEventRootsAreCachedButErrorsAreNot(t *testing.T) {
	t.Parallel()
	svc, _ := setupGuestTest(t)
	stream := newGuestEvents(svc, guestWith(guestSharedChat))
	removed := wrapStateUpdate(&leapmuxv1.WorkerStateUpdate{Update: &leapmuxv1.WorkerStateUpdate_AgentRemoved{
		AgentRemoved: &leapmuxv1.AgentStateRemoved{AgentId: guestSubagent},
	}})
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	assert.Nil(t, stream.forGuest(canceled, removed), "a failed lookup drops the event")
	assert.NotNil(t, stream.forGuest(t.Context(), removed), "the failure is not remembered")
	assert.NotNil(t, stream.forGuest(canceled, removed), "a known root needs no further lookup")
}

func TestGuestAgentStateIsRedactedOnAClone(t *testing.T) {
	t.Parallel()
	svc, _ := setupGuestTest(t)
	level := &leapmuxv1.AgentStateLevel{
		AgentId: guestSharedChat, Title: "Chat", ResumeHandle: "session-file", SpawnedByAgentId: guestOtherChat, ForkedFromAgentId: guestOtherChat,
	}
	original := proto.CloneOf(level)
	sent := newGuestEvents(svc, guestWith(guestSharedChat)).forGuest(t.Context(),
		wrapStateUpdate(&leapmuxv1.WorkerStateUpdate{Update: &leapmuxv1.WorkerStateUpdate_AgentState{AgentState: level}}))
	got := sent.GetStateUpdate().GetAgentState()
	assert.Equal(t, "Chat", got.GetTitle())
	assert.Empty(t, got.GetResumeHandle())
	assert.Empty(t, got.GetSpawnedByAgentId())
	assert.Empty(t, got.GetForkedFromAgentId())
	assert.True(t, proto.Equal(original, level), "the owner's subscribers share this message")
}

// The proof that sharing works at all: events go out under the owner's id, and a guest
// channel receives those of the shared chat live, and nothing else.
func TestGuestReceivesLiveEventsOfTheSharedChatOnly(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		guest   channel.Caller
		domains []leapmuxv1.WorkerStateDomain
	}{
		"the Hub's grant and no domains": {scopedGuest(guestSharedChat), nil},
		"every other domain requested": {guestWith(guestSharedChat), []leapmuxv1.WorkerStateDomain{
			leapmuxv1.WorkerStateDomain_WORKER_STATE_DOMAIN_WORKER_INFO, leapmuxv1.WorkerStateDomain_WORKER_STATE_DOMAIN_TERMINALS,
			leapmuxv1.WorkerStateDomain_WORKER_STATE_DOMAIN_ATTENTION, leapmuxv1.WorkerStateDomain_WORKER_STATE_DOMAIN_SSH_HOSTS,
			leapmuxv1.WorkerStateDomain_WORKER_STATE_DOMAIN_NOTIFICATIONS,
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			svc, d := setupGuestTest(t)
			seedTerminal(t, svc, "term-1")
			const clientID = "tab-1:worker-meta"
			payload, err := proto.Marshal(&leapmuxv1.WatchWorkerPrivateEventsRequest{ClientId: clientID, Domains: tc.domains})
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(t.Context())
			w, done := newTestWriter(), make(chan struct{})
			go func() {
				defer close(done)
				dispatchTestRequest(d, ctx, tc.guest, &leapmuxv1.InnerRpcRequest{
					Method: leapmuxv1connect.WorkerPrivateServiceWatchWorkerPrivateEventsProcedure, Payload: payload,
				}, w)
			}()
			t.Cleanup(func() {
				cancel()
				<-done
			})
			awaitEvent := func(match func(*leapmuxv1.WorkerPrivateEvent) bool) {
				t.Helper()
				require.Eventually(t, func() bool { return slices.ContainsFunc(decodePrivateFrames(t, w), match) }, 30*time.Second, 5*time.Millisecond)
			}
			awaitEvent(func(evt *leapmuxv1.WorkerPrivateEvent) bool {
				return evt.GetStateUpdate().GetBootstrapComplete() != nil
			})
			bootstrap := len(decodePrivateFrames(t, w))

			owner := svc.RegisteredBy()
			require.NotEqual(t, owner, tc.guest.UserID)
			for _, id := range []string{guestOtherChat, guestSpawned, guestSharedChat, guestSubagent} {
				svc.publishAgentState(t.Context(), id, clientID, 5)
				svc.PrivateEvents.PublishAgentTurnEnd(owner, id)
				svc.PrivateEvents.PublishAgentInputQueueRevision(owner, id, 7)
				svc.PrivateEvents.PublishAgentControls(owner, id, nil)
				svc.PrivateEvents.PublishTabRevealCommand(owner, leapmuxv1.TabType_TAB_TYPE_AGENT, id)
			}
			svc.PrivateEvents.PublishWorkerIdentity(owner, "PC", "", leapmuxv1.WorkerColor_WORKER_COLOR_UNSPECIFIED, "", 0)
			svc.PrivateEvents.PublishSshHostsChanged(owner, []*leapmuxv1.SshHost{{Id: "ssh-1"}})
			svc.PrivateEvents.PublishUserNotification(owner, &leapmuxv1.UserNotification{Id: "n1"})
			svc.PrivateEvents.PublishTerminalRemoved(owner, "term-1", false)
			// State goes out before commands, and commands in order, so nothing that was
			// published above can still arrive after this one.
			svc.PrivateEvents.PublishAgentInputReplyChanged(owner, guestSharedChat)
			awaitEvent(func(evt *leapmuxv1.WorkerPrivateEvent) bool {
				return evt.GetCommand().GetAgentInputReplyChanged() != nil
			})

			live := map[string]int{}
			for i, evt := range decodePrivateFrames(t, w) {
				assert.Zero(t, evt.GetAckedClientSeq(), "the owner's client id must not match the guest's")
				if evt.GetStateUpdate().GetBootstrapComplete() != nil {
					continue
				}
				agentID, ok := guestEventAgent(evt)
				require.True(t, ok, "unexpected event %v", evt)
				require.Contains(t, []string{guestSharedChat, guestSubagent}, agentID)
				if i >= bootstrap {
					live[agentID]++
				}
			}
			assert.Equal(t, map[string]int{guestSharedChat: 5, guestSubagent: 4}, live)
		})
	}
}

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	leapmuxv1 "github.com/leapmux/leapmux/generated/proto/leapmux/v1"
	"github.com/leapmux/leapmux/generated/proto/leapmux/v1/leapmuxv1connect"
	"github.com/leapmux/leapmux/internal/util/userid"
	"github.com/leapmux/leapmux/internal/worker/agent"
	"github.com/leapmux/leapmux/internal/worker/agent/agenttest"
	"github.com/leapmux/leapmux/internal/worker/channel"
	db "github.com/leapmux/leapmux/internal/worker/generated/db"
)

func updateProviderRPC(t *testing.T, ctx context.Context, dispatcher testRPCDispatcher) *testResponseWriter {
	t.Helper()
	payload, err := proto.Marshal(&leapmuxv1.UpdateAgentProviderRequest{Provider: leapmuxv1.AgentProvider_AGENT_PROVIDER_CLAUDE_CODE})
	require.NoError(t, err)
	w := newTestWriter()
	dispatchTestRequest(dispatcher, ctx, channel.LocalAgentCaller(userid.MustNew("user-1")), &leapmuxv1.InnerRpcRequest{
		Method:  leapmuxv1connect.WorkerAgentServiceUpdateAgentProviderProcedure,
		Payload: payload,
	}, w)
	return w
}

func TestRestartKeepsSession(t *testing.T) {
	t.Parallel()
	svc, _, _ := setupTestService(t)
	create := func(id, session string) {
		require.NoError(t, svc.Queries.CreateAgent(t.Context(), db.CreateAgentParams{
			ID: id, WorkingDir: t.TempDir(), AgentProvider: leapmuxv1.AgentProvider_AGENT_PROVIDER_CLAUDE_CODE,
		}))
		if session != "" {
			require.NoError(t, svc.Queries.UpdateAgentSessionID(t.Context(), db.UpdateAgentSessionIDParams{ID: id, AgentSessionID: session}))
		}
	}
	create("empty", "s1")
	create("used", "s2")
	_, err := svc.Queries.CreateMessage(t.Context(), db.CreateMessageParams{
		ID: "m1", AgentID: "used", AgentSessionID: "s2", Seq: 1, Content: []byte("{}"),
		Source:                         leapmuxv1.MessageSource_MESSAGE_SOURCE_USER,
		ContentCompression:             leapmuxv1.ContentCompression_CONTENT_COMPRESSION_NONE,
		SupplementalContentCompression: leapmuxv1.ContentCompression_CONTENT_COMPRESSION_NONE,
	})
	require.NoError(t, err)
	create("fork", "")
	require.NoError(t, svc.Queries.SetPendingFork(t.Context(), db.SetPendingForkParams{ID: "fork", PendingForkHandle: "s2", PendingForkSeq: 1}))

	assert.False(t, svc.restartKeepsSession("empty"))
	assert.True(t, svc.restartKeepsSession("used"))
	assert.True(t, svc.restartKeepsSession("fork"))
	assert.False(t, svc.restartKeepsSession("missing"))
}

func TestUpdateAgentProvider(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T, update func(version *string) agent.UpdateFunc) testRPCDispatcher {
		reg, ok := testRegistry.Registration(leapmuxv1.AgentProvider_AGENT_PROVIDER_CLAUDE_CODE)
		require.True(t, ok)
		require.NotNil(t, reg.Update, "Claude Code has an update command")
		version := "2.1.322"
		reg.InspectInstallation = func(context.Context, agent.Options, agent.Lookup) agent.Installation {
			return agent.Installation{Version: version}
		}
		reg.Update = update(&version)
		_, dispatcher, _ := setupTestService(t, withRegistry(agenttest.MustNewRegistry(reg)))
		return dispatcher
	}

	t.Run("reports both versions, also after the caller disconnects", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		dispatcher := setup(t, func(version *string) agent.UpdateFunc {
			return func(ctx context.Context, _ agent.Options) error {
				cancel()
				*version = "2.1.358"
				return ctx.Err()
			}
		})
		w := updateProviderRPC(t, ctx, dispatcher)
		require.Empty(t, w.errors)
		require.Len(t, w.responses, 1)
		var resp leapmuxv1.UpdateAgentProviderResponse
		require.NoError(t, proto.Unmarshal(w.responses[0].GetPayload(), &resp))
		assert.Equal(t, "2.1.322", resp.GetPreviousVersion())
		assert.Equal(t, "2.1.358", resp.GetVersion())
		assert.Empty(t, resp.GetRunningAgentIds())
	})

	t.Run("refuses a second update while one runs", func(t *testing.T) {
		t.Parallel()
		var dispatcher testRPCDispatcher
		var second *testResponseWriter
		dispatcher = setup(t, func(*string) agent.UpdateFunc {
			return func(context.Context, agent.Options) error {
				second = updateProviderRPC(t, t.Context(), dispatcher)
				return nil
			}
		})
		first := updateProviderRPC(t, t.Context(), dispatcher)
		assert.Empty(t, first.errors)
		require.Len(t, second.errors, 1)
		assert.Equal(t, int32(codes.FailedPrecondition), second.errors[0].code)
		assert.Contains(t, second.errors[0].message, "already runs")
	})

	t.Run("returns the failure of the command", func(t *testing.T) {
		t.Parallel()
		dispatcher := setup(t, func(*string) agent.UpdateFunc {
			return func(context.Context, agent.Options) error { return errors.New("exit status 1: no network") }
		})
		w := updateProviderRPC(t, t.Context(), dispatcher)
		require.Len(t, w.errors, 1)
		assert.Equal(t, int32(codes.FailedPrecondition), w.errors[0].code)
	})
}

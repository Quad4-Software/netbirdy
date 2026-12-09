package server

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/codes"
	gstatus "google.golang.org/grpc/status"

	"github.com/netbirdio/netbird/client/proto"
)

func TestCleanStateRefusesUnidentifiedCaller(t *testing.T) {
	s := &Server{}
	_, err := s.CleanState(context.Background(), &proto.CleanStateRequest{})
	assert.Equal(t, codes.PermissionDenied, gstatus.Code(err))
}

func TestDeleteStateRefusesUnidentifiedCaller(t *testing.T) {
	s := &Server{}
	_, err := s.DeleteState(context.Background(), &proto.DeleteStateRequest{})
	assert.Equal(t, codes.PermissionDenied, gstatus.Code(err))
}

func TestCleanState_NilConnectClientWithIdentifiedCaller(t *testing.T) {
	s := newTestServer()
	s.connectClient = nil
	s.profileManager = nil

	assert.NotPanics(t, func() {
		_, _ = s.CleanState(userCtx(), &proto.CleanStateRequest{All: true})
	})
}

func TestDeleteState_NilConnectClientWithIdentifiedCaller(t *testing.T) {
	s := newTestServer()
	s.connectClient = nil
	s.profileManager = nil

	assert.NotPanics(t, func() {
		_, _ = s.DeleteState(userCtx(), &proto.DeleteStateRequest{All: true})
	})
}

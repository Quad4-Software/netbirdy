package server

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/codes"
	gstatus "google.golang.org/grpc/status"

	"github.com/netbirdio/netbird/client/proto"
)

func TestSetLogLevelRefusesUnidentifiedCaller(t *testing.T) {
	s := &Server{}
	_, err := s.SetLogLevel(context.Background(), &proto.SetLogLevelRequest{Level: proto.LogLevel_INFO})
	assert.Equal(t, codes.PermissionDenied, gstatus.Code(err))
}

func TestGetLogLevelRefusesUnidentifiedCaller(t *testing.T) {
	s := &Server{}
	_, err := s.GetLogLevel(context.Background(), &proto.GetLogLevelRequest{})
	assert.Equal(t, codes.PermissionDenied, gstatus.Code(err))
}

func TestSetSyncResponsePersistenceRefusesUnidentifiedCaller(t *testing.T) {
	s := &Server{}
	_, err := s.SetSyncResponsePersistence(context.Background(), &proto.SetSyncResponsePersistenceRequest{Enabled: true})
	assert.Equal(t, codes.PermissionDenied, gstatus.Code(err))
}

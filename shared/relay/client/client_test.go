package client

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	log "github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/netbirdio/netbird/client/iface"
	"github.com/netbirdio/netbird/shared/peerauth"
	"github.com/netbirdio/netbird/shared/peerauth/peercert"
	"github.com/netbirdio/netbird/shared/relay/auth/allow"
	"github.com/netbirdio/netbird/shared/relay/auth/hmac"
	"github.com/netbirdio/netbird/shared/relay/messages"
	"github.com/netbirdio/netbird/util"
	"github.com/netbirdio/netbird/util/tlspolicy"

	"github.com/netbirdio/netbird/relay/server"
)

var (
	hmacTokenStore = &hmac.TokenStore{}
)

func TestMain(m *testing.M) {
	_ = util.InitLog("debug", util.LogConsole)
	// The system certificate pool is cached on first use, so the test CA
	// that the mTLS servers use must be in place before any test runs.
	dir, err := os.MkdirTemp("", "relay-test-ca")
	if err == nil {
		if caFile, caCert, caKey := issueTestCA2(dir); caCert != nil {
			os.Setenv("SSL_CERT_FILE", caFile) //nolint:errcheck
			testCACert = caCert
			testCAKey = caKey
		}
	}
	code := m.Run()
	os.Exit(code)
}

// newClientTestServerConfig creates a new server config for client testing with the given address
func newClientTestServerConfig(address string) server.Config {
	return server.Config{
		Meter:          otel.Meter(""),
		ExposedAddress: "rel://" + address,
		TLSSupport:     false,
		AuthValidator:  &allow.Auth{},
	}
}

func TestClient(t *testing.T) {
	ctx := context.Background()
	serverListenAddr := "127.0.0.1:50001"
	serverCfg := newClientTestServerConfig(serverListenAddr)

	srv, err := server.NewServer(serverCfg)
	if err != nil {
		t.Fatalf("failed to create server: %s", err)
	}
	errChan := make(chan error, 1)
	go func() {
		listenCfg := server.ListenerConfig{Address: serverListenAddr}
		err := srv.Listen(listenCfg)
		if err != nil {
			errChan <- err
		}
	}()

	defer func() {
		err := srv.Shutdown(ctx)
		if err != nil {
			t.Errorf("failed to close server: %s", err)
		}
	}()

	// wait for server to start
	if err := waitForServerToStart(errChan); err != nil {
		t.Fatalf("failed to start server: %s", err)
	}
	t.Log("alice connecting to server")
	clientAlice := NewClient(serverCfg.ExposedAddress, hmacTokenStore, "alice", iface.DefaultMTU)
	err = clientAlice.Connect(ctx)
	if err != nil {
		t.Fatalf("failed to connect to server: %s", err)
	}
	defer clientAlice.Close()

	t.Log("placeholder connecting to server")
	clientPlaceHolder := NewClient(serverCfg.ExposedAddress, hmacTokenStore, "clientPlaceHolder", iface.DefaultMTU)
	err = clientPlaceHolder.Connect(ctx)
	if err != nil {
		t.Fatalf("failed to connect to server: %s", err)
	}
	defer clientPlaceHolder.Close()

	t.Log("Bob connecting to server")
	clientBob := NewClient(serverCfg.ExposedAddress, hmacTokenStore, "bob", iface.DefaultMTU)
	err = clientBob.Connect(ctx)
	if err != nil {
		t.Fatalf("failed to connect to server: %s", err)
	}
	defer clientBob.Close()

	t.Log("Alice open connection to Bob")
	connAliceToBob, err := clientAlice.OpenConn(ctx, "bob")
	if err != nil {
		t.Fatalf("failed to bind channel: %s", err)
	}

	t.Log("Bob open connection to Alice")
	connBobToAlice, err := clientBob.OpenConn(ctx, "alice")
	if err != nil {
		t.Fatalf("failed to bind channel: %s", err)
	}

	payload := "hello bob, I am alice"
	_, err = connAliceToBob.Write([]byte(payload))
	if err != nil {
		t.Fatalf("failed to write to channel: %s", err)
	}
	log.Debugf("alice sent message to bob")

	buf := make([]byte, 65535)
	n, err := connBobToAlice.Read(buf)
	if err != nil {
		t.Fatalf("failed to read from channel: %s", err)
	}
	log.Debugf("on new message from alice to bob")

	if payload != string(buf[:n]) {
		t.Fatalf("expected %s, got %s", payload, string(buf[:n]))
	}
}

func TestRegistration(t *testing.T) {
	ctx := context.Background()
	serverListenAddr := "127.0.0.1:50101"
	serverCfg := newClientTestServerConfig(serverListenAddr)
	srvCfg := server.ListenerConfig{Address: serverListenAddr}
	srv, err := server.NewServer(serverCfg)
	if err != nil {
		t.Fatalf("failed to create server: %s", err)
	}
	errChan := make(chan error, 1)
	go func() {
		err := srv.Listen(srvCfg)
		if err != nil {
			errChan <- err
		}
	}()

	// wait for server to start
	if err := waitForServerToStart(errChan); err != nil {
		t.Fatalf("failed to start server: %s", err)
	}

	clientAlice := NewClient(serverCfg.ExposedAddress, hmacTokenStore, "alice", iface.DefaultMTU)
	err = clientAlice.Connect(ctx)
	if err != nil {
		_ = srv.Shutdown(ctx)
		t.Fatalf("failed to connect to server: %s", err)
	}
	err = clientAlice.Close()
	if err != nil {
		t.Errorf("failed to close conn: %s", err)
	}
	err = srv.Shutdown(ctx)
	if err != nil {
		t.Errorf("failed to close server: %s", err)
	}
}

func TestRegistrationTimeout(t *testing.T) {
	ctx := context.Background()
	fakeUDPListener, err := net.ListenUDP("udp", &net.UDPAddr{
		Port: 50201,
		IP:   net.ParseIP("0.0.0.0"),
	})
	if err != nil {
		t.Fatalf("failed to bind UDP server: %s", err)
	}
	defer func(fakeUDPListener *net.UDPConn) {
		_ = fakeUDPListener.Close()
	}(fakeUDPListener)

	fakeTCPListener, err := net.ListenTCP("tcp", &net.TCPAddr{
		Port: 50201,
		IP:   net.ParseIP("0.0.0.0"),
	})
	if err != nil {
		t.Fatalf("failed to bind TCP server: %s", err)
	}
	defer func(fakeTCPListener *net.TCPListener) {
		_ = fakeTCPListener.Close()
	}(fakeTCPListener)

	clientAlice := NewClient("127.0.0.1:50201", hmacTokenStore, "alice", iface.DefaultMTU)
	err = clientAlice.Connect(ctx)
	if err == nil {
		t.Errorf("failed to connect to server: %s", err)
	}
	log.Debugf("%s", err)
	err = clientAlice.Close()
	if err != nil {
		t.Errorf("failed to close conn: %s", err)
	}
}

func TestEcho(t *testing.T) {
	ctx := context.Background()
	serverListenAddr := "127.0.0.1:50301"
	serverCfg := newClientTestServerConfig(serverListenAddr)
	idAlice := "alice"
	idBob := "bob"
	srvCfg := server.ListenerConfig{Address: serverListenAddr}
	srv, err := server.NewServer(serverCfg)
	if err != nil {
		t.Fatalf("failed to create server: %s", err)
	}
	errChan := make(chan error, 1)
	go func() {
		err := srv.Listen(srvCfg)
		if err != nil {
			errChan <- err
		}
	}()

	defer func() {
		err := srv.Shutdown(ctx)
		if err != nil {
			t.Errorf("failed to close server: %s", err)
		}
	}()

	// wait for servers to start
	if err := waitForServerToStart(errChan); err != nil {
		t.Fatalf("failed to start server: %s", err)
	}

	clientAlice := NewClient(serverCfg.ExposedAddress, hmacTokenStore, idAlice, iface.DefaultMTU)
	err = clientAlice.Connect(ctx)
	if err != nil {
		t.Fatalf("failed to connect to server: %s", err)
	}
	defer func() {
		err := clientAlice.Close()
		if err != nil {
			t.Errorf("failed to close Alice client: %s", err)
		}
	}()

	clientBob := NewClient(serverCfg.ExposedAddress, hmacTokenStore, idBob, iface.DefaultMTU)
	err = clientBob.Connect(ctx)
	if err != nil {
		t.Fatalf("failed to connect to server: %s", err)
	}
	defer func() {
		err := clientBob.Close()
		if err != nil {
			t.Errorf("failed to close Bob client: %s", err)
		}
	}()

	connAliceToBob, err := clientAlice.OpenConn(ctx, idBob)
	if err != nil {
		t.Fatalf("failed to bind channel: %s", err)
	}

	connBobToAlice, err := clientBob.OpenConn(ctx, idAlice)
	if err != nil {
		t.Fatalf("failed to bind channel: %s", err)
	}

	payload := "hello bob, I am alice"
	_, err = connAliceToBob.Write([]byte(payload))
	if err != nil {
		t.Fatalf("failed to write to channel: %s", err)
	}

	buf := make([]byte, 65535)
	n, err := connBobToAlice.Read(buf)
	if err != nil {
		t.Fatalf("failed to read from channel: %s", err)
	}

	_, err = connBobToAlice.Write(buf[:n])
	if err != nil {
		t.Fatalf("failed to write to channel: %s", err)
	}

	n, err = connAliceToBob.Read(buf)
	if err != nil {
		t.Fatalf("failed to read from channel: %s", err)
	}

	if payload != string(buf[:n]) {
		t.Fatalf("expected %s, got %s", payload, string(buf[:n]))
	}
}

func TestBindToUnavailabePeer(t *testing.T) {
	ctx := context.Background()
	serverListenAddr := "127.0.0.1:50401"
	serverCfg := newClientTestServerConfig(serverListenAddr)

	srvCfg := server.ListenerConfig{Address: serverListenAddr}
	srv, err := server.NewServer(serverCfg)
	if err != nil {
		t.Fatalf("failed to create server: %s", err)
	}
	errChan := make(chan error, 1)
	go func() {
		err := srv.Listen(srvCfg)
		if err != nil {
			errChan <- err
		}
	}()

	defer func() {
		log.Infof("closing server")
		err := srv.Shutdown(ctx)
		if err != nil {
			t.Errorf("failed to close server: %s", err)
		}
	}()

	// wait for servers to start
	if err := waitForServerToStart(errChan); err != nil {
		t.Fatalf("failed to start server: %s", err)
	}

	clientAlice := NewClient(serverCfg.ExposedAddress, hmacTokenStore, "alice", iface.DefaultMTU)
	err = clientAlice.Connect(ctx)
	if err != nil {
		t.Errorf("failed to connect to server: %s", err)
	}
	_, err = clientAlice.OpenConn(ctx, "bob")
	if err == nil {
		t.Errorf("expected error when binding to unavailable peer, got nil")
	}

	log.Infof("closing client")
	err = clientAlice.Close()
	if err != nil {
		t.Errorf("failed to close client: %s", err)
	}
}

func TestBindReconnect(t *testing.T) {
	ctx := context.Background()
	serverListenAddr := "127.0.0.1:50501"
	serverCfg := newClientTestServerConfig(serverListenAddr)

	srvCfg := server.ListenerConfig{Address: serverListenAddr}
	srv, err := server.NewServer(serverCfg)
	if err != nil {
		t.Fatalf("failed to create server: %s", err)
	}
	errChan := make(chan error, 1)
	go func() {
		err := srv.Listen(srvCfg)
		if err != nil {
			errChan <- err
		}
	}()

	defer func() {
		log.Infof("closing server")
		err := srv.Shutdown(ctx)
		if err != nil {
			t.Errorf("failed to close server: %s", err)
		}
	}()

	// wait for servers to start
	if err := waitForServerToStart(errChan); err != nil {
		t.Fatalf("failed to start server: %s", err)
	}

	clientAlice := NewClient(serverCfg.ExposedAddress, hmacTokenStore, "alice", iface.DefaultMTU)
	err = clientAlice.Connect(ctx)
	if err != nil {
		t.Fatalf("failed to connect to server: %s", err)
	}

	clientBob := NewClient(serverCfg.ExposedAddress, hmacTokenStore, "bob", iface.DefaultMTU)
	err = clientBob.Connect(ctx)
	if err != nil {
		t.Errorf("failed to connect to server: %s", err)
	}

	_, err = clientAlice.OpenConn(ctx, "bob")
	if err != nil {
		t.Fatalf("failed to bind channel: %s", err)
	}

	chBob, err := clientBob.OpenConn(ctx, "alice")
	if err != nil {
		t.Errorf("failed to bind channel: %s", err)
	}

	log.Infof("closing client Alice")
	err = clientAlice.Close()
	if err != nil {
		t.Errorf("failed to close client: %s", err)
	}

	testString := "hello alice, I am bob"

	// The teardown of alice's session reaches bob asynchronously through the
	// server, so wait for the actual close event before writing. Waiting
	// before alice reconnects keeps this deterministic: once she is back
	// online the server may never report her as offline at all.
	select {
	case <-chBob.Context().Done():
	case <-time.After(10 * time.Second):
		t.Fatal("bob's channel to the closed alice session was not torn down")
	}
	if _, err = chBob.Write([]byte(testString)); err == nil {
		t.Errorf("expected error when writing to a torn down channel, got nil")
	}

	clientAlice = NewClient(serverCfg.ExposedAddress, hmacTokenStore, "alice", iface.DefaultMTU)
	err = clientAlice.Connect(ctx)
	if err != nil {
		t.Errorf("failed to connect to server: %s", err)
	}

	chAlice, err := clientAlice.OpenConn(ctx, "bob")
	if err != nil {
		t.Errorf("failed to bind channel: %s", err)
	}

	chBob, err = clientBob.OpenConn(ctx, "alice")
	if err != nil {
		t.Fatalf("failed to bind channel: %s", err)
	}

	_, err = chBob.Write([]byte(testString))
	if err != nil {
		t.Errorf("failed to write to channel: %s", err)
	}

	buf := make([]byte, 65535)
	n, err := chAlice.Read(buf)
	if err != nil {
		t.Errorf("failed to read from channel: %s", err)
	}

	if testString != string(buf[:n]) {
		t.Errorf("expected %s, got %s", testString, string(buf[:n]))
	}

	log.Infof("closing client")
	err = clientAlice.Close()
	if err != nil {
		t.Errorf("failed to close client: %s", err)
	}
}

func TestCloseConn(t *testing.T) {
	ctx := context.Background()
	serverListenAddr := "127.0.0.1:50601"
	serverCfg := newClientTestServerConfig(serverListenAddr)

	srvCfg := server.ListenerConfig{Address: serverListenAddr}
	srv, err := server.NewServer(serverCfg)
	if err != nil {
		t.Fatalf("failed to create server: %s", err)
	}
	errChan := make(chan error, 1)
	go func() {
		err := srv.Listen(srvCfg)
		if err != nil {
			errChan <- err
		}
	}()

	defer func() {
		log.Infof("closing server")
		err := srv.Shutdown(ctx)
		if err != nil {
			t.Errorf("failed to close server: %s", err)
		}
	}()

	// wait for servers to start
	if err := waitForServerToStart(errChan); err != nil {
		t.Fatalf("failed to start server: %s", err)
	}

	bob := NewClient(serverCfg.ExposedAddress, hmacTokenStore, "bob", iface.DefaultMTU)
	err = bob.Connect(ctx)
	if err != nil {
		t.Errorf("failed to connect to server: %s", err)
	}

	clientAlice := NewClient(serverCfg.ExposedAddress, hmacTokenStore, "alice", iface.DefaultMTU)
	err = clientAlice.Connect(ctx)
	if err != nil {
		t.Errorf("failed to connect to server: %s", err)
	}

	conn, err := clientAlice.OpenConn(ctx, "bob")
	if err != nil {
		t.Errorf("failed to bind channel: %s", err)
	}

	log.Infof("closing connection")
	err = conn.Close()
	if err != nil {
		t.Errorf("failed to close connection: %s", err)
	}

	_, err = conn.Read(make([]byte, 1))
	if err == nil {
		t.Errorf("unexpected reading from closed connection")
	}

	_, err = conn.Write([]byte("hello"))
	if err == nil {
		t.Errorf("unexpected writing from closed connection")
	}
}

func TestCloseRelayConn(t *testing.T) {
	ctx := context.Background()
	serverListenAddr := "127.0.0.1:50701"
	serverCfg := newClientTestServerConfig(serverListenAddr)

	srvCfg := server.ListenerConfig{Address: serverListenAddr}
	srv, err := server.NewServer(serverCfg)
	if err != nil {
		t.Fatalf("failed to create server: %s", err)
	}
	errChan := make(chan error, 1)
	go func() {
		err := srv.Listen(srvCfg)
		if err != nil {
			errChan <- err
		}
	}()

	defer func() {
		err := srv.Shutdown(ctx)
		if err != nil {
			log.Errorf("failed to close server: %s", err)
		}
	}()

	// wait for servers to start
	if err := waitForServerToStart(errChan); err != nil {
		t.Fatalf("failed to start server: %s", err)
	}

	bob := NewClient(serverCfg.ExposedAddress, hmacTokenStore, "bob", iface.DefaultMTU)
	err = bob.Connect(ctx)
	if err != nil {
		t.Fatalf("failed to connect to server: %s", err)
	}

	clientAlice := NewClient(serverCfg.ExposedAddress, hmacTokenStore, "alice", iface.DefaultMTU)
	err = clientAlice.Connect(ctx)
	if err != nil {
		t.Fatalf("failed to connect to server: %s", err)
	}

	conn, err := clientAlice.OpenConn(ctx, "bob")
	if err != nil {
		t.Errorf("failed to bind channel: %s", err)
	}

	_ = clientAlice.CurrentSession().conn.Close()

	_, err = conn.Read(make([]byte, 1))
	if err == nil {
		t.Errorf("unexpected reading from closed connection")
	}

	_, err = clientAlice.OpenConn(ctx, "bob")
	if err == nil {
		t.Errorf("unexpected opening connection to closed server")
	}
}

func TestCloseByServer(t *testing.T) {
	ctx := context.Background()
	serverListenAddr := "127.0.0.1:50801"
	serverCfg := newClientTestServerConfig(serverListenAddr)

	srvCfg := server.ListenerConfig{Address: serverListenAddr}
	srv1, err := server.NewServer(serverCfg)
	if err != nil {
		t.Fatalf("failed to create server: %s", err)
	}
	errChan := make(chan error, 1)

	go func() {
		err := srv1.Listen(srvCfg)
		if err != nil {
			errChan <- err
		}
	}()

	// wait for servers to start
	if err := waitForServerToStart(errChan); err != nil {
		t.Fatalf("failed to start server: %s", err)
	}

	idAlice := "alice"
	log.Debugf("connect by alice")
	relayClient := NewClient(serverCfg.ExposedAddress, hmacTokenStore, idAlice, iface.DefaultMTU)
	if err = relayClient.Connect(ctx); err != nil {
		log.Fatalf("failed to connect to server: %s", err)
	}
	defer func() {
		if err := relayClient.Close(); err != nil {
			log.Errorf("failed to close client: %s", err)
		}
	}()

	s := relayClient.CurrentSession()

	err = srv1.Shutdown(ctx)
	if err != nil {
		t.Fatalf("failed to close server: %s", err)
	}

	waitCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if !s.Wait(waitCtx) {
		log.Errorf("timeout waiting for client to disconnect")
	}

	_, err = relayClient.OpenConn(ctx, "bob")
	if err == nil {
		t.Errorf("unexpected opening connection to closed server")
	}
}

func TestSessionEndObservedAfterDrop(t *testing.T) {
	ctx := context.Background()
	serverListenAddr := "127.0.0.1:51101"
	serverCfg := newClientTestServerConfig(serverListenAddr)

	srv, err := server.NewServer(serverCfg)
	require.NoError(t, err, "create server")
	errChan := make(chan error, 1)
	go func() {
		if err := srv.Listen(server.ListenerConfig{Address: serverListenAddr}); err != nil {
			errChan <- err
		}
	}()
	t.Cleanup(func() {
		if err := srv.Shutdown(ctx); err != nil {
			t.Errorf("failed to close server: %s", err)
		}
	})
	require.NoError(t, waitForServerToStart(errChan), "start server")

	relayClient := NewClient(serverCfg.ExposedAddress, hmacTokenStore, "alice", iface.DefaultMTU)
	t.Cleanup(func() {
		if err := relayClient.Close(); err != nil {
			t.Errorf("failed to close client: %s", err)
		}
	})

	first, err := relayClient.ConnectSession(ctx)
	require.NoError(t, err, "connect to server")

	dropSession(t, first)

	lateCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	assert.True(t, first.Wait(lateCtx), "an observer that starts waiting after the drop must still see the session as ended")
	assert.False(t, relayClient.Ready(), "client must not report ready once its session ended")
	_, err = relayClient.OpenConn(ctx, "bob")
	assert.Error(t, err, "a relayed connection must not open on an ended session")

	second, err := relayClient.ConnectSession(ctx)
	require.NoError(t, err, "reconnect on the same client")
	require.NotSame(t, first, second, "a reconnect must start a new session")

	// The session has already ended, so Close does nothing here and only shows
	// that repeating it is safe. DetachSession is the late cleanup of the old
	// connection, arriving after the client has already reconnected.
	require.NoError(t, first.Close(true))
	relayClient.DetachSession(first)

	assert.False(t, second.isClosed(), "tearing down the old session must not end the new one")
	assert.Same(t, second, relayClient.CurrentSession(), "the new session must stay the client's current one")
	assert.True(t, relayClient.Ready(), "client must stay ready on the new session")
}

func TestCloseByClient(t *testing.T) {
	ctx := context.Background()
	serverListenAddr := "127.0.0.1:50901"
	serverCfg := newClientTestServerConfig(serverListenAddr)

	srvCfg := server.ListenerConfig{Address: serverListenAddr}
	srv, err := server.NewServer(serverCfg)
	if err != nil {
		t.Fatalf("failed to create server: %s", err)
	}
	errChan := make(chan error, 1)
	go func() {
		err := srv.Listen(srvCfg)
		if err != nil {
			errChan <- err
		}
	}()

	// wait for servers to start
	if err := waitForServerToStart(errChan); err != nil {
		t.Fatalf("failed to start server: %s", err)
	}

	idAlice := "alice"
	log.Debugf("connect by alice")
	relayClient := NewClient(serverCfg.ExposedAddress, hmacTokenStore, idAlice, iface.DefaultMTU)
	err = relayClient.Connect(ctx)
	if err != nil {
		log.Fatalf("failed to connect to server: %s", err)
	}

	err = relayClient.Close()
	if err != nil {
		t.Errorf("failed to close client: %s", err)
	}

	_, err = relayClient.OpenConn(ctx, "bob")
	if err == nil {
		t.Errorf("unexpected opening connection to closed server")
	}

	err = srv.Shutdown(ctx)
	if err != nil {
		t.Fatalf("failed to close server: %s", err)
	}
}

func TestCloseNotDrainedChannel(t *testing.T) {
	ctx := context.Background()
	serverListenAddr := "127.0.0.1:51001"
	serverCfg := newClientTestServerConfig(serverListenAddr)
	idAlice := "alice"
	idBob := "bob"
	srvCfg := server.ListenerConfig{Address: serverListenAddr}
	srv, err := server.NewServer(serverCfg)
	if err != nil {
		t.Fatalf("failed to create server: %s", err)
	}
	errChan := make(chan error, 1)
	go func() {
		err := srv.Listen(srvCfg)
		if err != nil {
			errChan <- err
		}
	}()

	defer func() {
		err := srv.Shutdown(ctx)
		if err != nil {
			t.Errorf("failed to close server: %s", err)
		}
	}()

	// wait for servers to start
	if err := waitForServerToStart(errChan); err != nil {
		t.Fatalf("failed to start server: %s", err)
	}

	clientAlice := NewClient(serverCfg.ExposedAddress, hmacTokenStore, idAlice, iface.DefaultMTU)
	err = clientAlice.Connect(ctx)
	if err != nil {
		t.Fatalf("failed to connect to server: %s", err)
	}
	defer func() {
		err := clientAlice.Close()
		if err != nil {
			t.Errorf("failed to close Alice client: %s", err)
		}
	}()

	clientBob := NewClient(serverCfg.ExposedAddress, hmacTokenStore, idBob, iface.DefaultMTU)
	err = clientBob.Connect(ctx)
	if err != nil {
		t.Fatalf("failed to connect to server: %s", err)
	}
	defer func() {
		err := clientBob.Close()
		if err != nil {
			t.Errorf("failed to close Bob client: %s", err)
		}
	}()

	connAliceToBob, err := clientAlice.OpenConn(ctx, idBob)
	if err != nil {
		t.Fatalf("failed to bind channel: %s", err)
	}

	connBobToAlice, err := clientBob.OpenConn(ctx, idAlice)
	if err != nil {
		t.Fatalf("failed to bind channel: %s", err)
	}

	payload := "hello bob, I am alice"
	// the internal channel buffer size is 2. So we should overflow it
	for i := 0; i < 5; i++ {
		_, err = connAliceToBob.Write([]byte(payload))
		if err != nil {
			t.Fatalf("failed to write to channel: %s", err)
		}

	}

	// wait for delivery
	time.Sleep(1 * time.Second)
	err = connBobToAlice.Close()
	if err != nil {
		t.Errorf("failed to close channel: %s", err)
	}
}

func waitForServerToStart(errChan chan error) error {
	select {
	case err := <-errChan:
		if err != nil {
			return err
		}
	case <-time.After(300 * time.Millisecond):
		return nil
	}
	return nil
}

func TestClient_AuthMsgWithAuthTokenCarriesProof(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	token := []byte("opaque auth token")
	store := &hmac.TokenStore{}
	require.NoError(t, store.UpdateAuthToken(token))

	c := NewClient("rels://Relay.Example.com:443", store, "alice", iface.DefaultMTU)
	c.authKey = priv

	msg, advertised, err := c.authMsg()
	require.NoError(t, err)
	assert.Equal(t, messages.ProtocolV2, advertised, "the auth token must be presented with protocol v2")

	peerID, gotToken, err := messages.UnmarshalAuthMsg(msg)
	require.NoError(t, err)
	assert.Equal(t, messages.HashID("alice"), *peerID, "the envelope must carry the peer ID")
	assert.Equal(t, token, gotToken, "the envelope must carry the auth token unchanged")

	// What a relay verifier reads from the extension area must verify for its own hostname.
	ext := msg[bytes.Index(msg, token)+len(token):]
	proof, err := peerauth.UnmarshalRelayExtension(ext)
	require.NoError(t, err)
	assert.NoError(t, peerauth.VerifyProof(pub, peerauth.ServiceRelay, token, proof, []string{"relay.example.com"}, time.Now(), peerauth.DefaultSkew))
	assert.Error(t, peerauth.VerifyProof(pub, peerauth.ServiceSignal, token, proof, nil, time.Now(), peerauth.DefaultSkew),
		"a relay proof must not verify as a Signal proof")
}

func TestClient_AuthMsgWithLegacyTokenIsUnchanged(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	store := &hmac.TokenStore{}
	require.NoError(t, store.UpdateToken(&hmac.Token{Payload: "payload", Signature: "c2ln"}))

	c := NewClient("rels://relay.example.com:443", store, "alice", iface.DefaultMTU)
	c.authKey = priv

	msg, advertised, err := c.authMsg()
	require.NoError(t, err)
	want, err := messages.MarshalAuthMsg(messages.HashID("alice"), store.TokenBinary())
	require.NoError(t, err)
	assert.Equal(t, messages.CurrentProtocolVersion, advertised, "a legacy token must keep the legacy protocol version")
	assert.Equal(t, want, msg, "a legacy token must produce the auth message of today")
}

func TestClient_AuthTokenWithoutAuthKeyFails(t *testing.T) {
	store := &hmac.TokenStore{}
	require.NoError(t, store.UpdateAuthToken([]byte("opaque auth token")))
	c := NewClient("rels://relay.example.com:443", store, "alice", iface.DefaultMTU)

	_, _, err := c.authMsg()
	assert.Error(t, err, "an auth token cannot be presented without the key that signs its proof")
}

// A relay verifying bound tokens selects v2 for an authenticated client, which must still
// exchange data with a legacy client on v1.
func TestClient_AuthenticatedClientTalksToLegacyClient(t *testing.T) {
	ctx := context.Background()
	serverListenAddr := "127.0.0.1:51101"
	mgmtPub, mgmtKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	keys, err := peerauth.NewEd25519Keys([]ed25519.PublicKey{mgmtPub})
	require.NoError(t, err)
	serverCfg := newClientTestServerConfig(serverListenAddr)
	serverCfg.PeerAuth = server.PeerAuthConfig{Keys: keys}
	srv, err := server.NewServer(serverCfg)
	require.NoError(t, err)
	listenErr := make(chan error, 1)
	go func() {
		listenErr <- srv.Listen(server.ListenerConfig{Address: serverListenAddr})
	}()
	t.Cleanup(func() {
		assert.NoError(t, srv.Shutdown(ctx), "relay shutdown")
	})
	// Eventually runs the condition on another goroutine, where require must not fail the test.
	var listenFailure error
	require.Eventually(t, func() bool {
		select {
		case listenFailure = <-listenErr:
			return true
		default:
		}
		conn, err := net.Dial("tcp", serverListenAddr)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 5*time.Second, 20*time.Millisecond, "relay must start listening")
	require.NoError(t, listenFailure, "relay listen")

	aliceWG, err := wgtypes.GenerateKey()
	require.NoError(t, err)
	alicePub, alicePriv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	token, err := peerauth.IssueEd25519Token(mgmtKey, peerauth.Token{
		Expiry:  time.Now().Add(time.Hour),
		WGPub:   aliceWG.PublicKey(),
		AuthPub: alicePub,
	})
	require.NoError(t, err)
	aliceStore := &hmac.TokenStore{}
	require.NoError(t, aliceStore.UpdateAuthToken(token))
	aliceID := aliceWG.PublicKey().String()
	clientAlice := NewClient(serverCfg.ExposedAddress, aliceStore, aliceID, iface.DefaultMTU)
	clientAlice.authKey = alicePriv
	require.NoError(t, clientAlice.Connect(ctx))
	t.Cleanup(func() { _ = clientAlice.Close() })
	assert.Equal(t, messages.ProtocolV2, clientAlice.CurrentSession().encoder.Version(), "the relay must select v2 for the authenticated client")
	instanceURL := srv.InstanceURL()
	aliceInstanceURL, err := clientAlice.ServerInstanceURL()
	require.NoError(t, err)
	assert.Equal(t, instanceURL.String(), aliceInstanceURL, "the v2 client must read the instance URL from the response envelope")

	clientBob := NewClient(serverCfg.ExposedAddress, hmacTokenStore, "bob", iface.DefaultMTU)
	require.NoError(t, clientBob.Connect(ctx))
	t.Cleanup(func() { _ = clientBob.Close() })
	bobInstanceURL, err := clientBob.ServerInstanceURL()
	require.NoError(t, err)
	assert.Equal(t, instanceURL.String(), bobInstanceURL, "the v1 client must read the instance URL from the v1 response")

	connAliceToBob, err := clientAlice.OpenConn(ctx, "bob")
	require.NoError(t, err)
	connBobToAlice, err := clientBob.OpenConn(ctx, aliceID)
	require.NoError(t, err)

	payload := []byte("hello bob, I am alice")
	_, err = connAliceToBob.Write(payload)
	require.NoError(t, err)
	buf := make([]byte, 65535)
	n := readWithin(t, connBobToAlice, buf, 5*time.Second)
	assert.Equal(t, payload, buf[:n], "bob must receive alice's data")

	_, err = connBobToAlice.Write([]byte("hi alice"))
	require.NoError(t, err)
	n = readWithin(t, connAliceToBob, buf, 5*time.Second)
	assert.Equal(t, []byte("hi alice"), buf[:n], "alice must receive bob's data")
}

// readWithin fails the test when nothing arrives in time: relay conns do not support deadlines.
func readWithin(t *testing.T, conn net.Conn, buf []byte, timeout time.Duration) int {
	t.Helper()
	type result struct {
		n   int
		err error
	}
	done := make(chan result, 1)
	go func() {
		n, err := conn.Read(buf)
		done <- result{n, err}
	}()
	select {
	case r := <-done:
		require.NoError(t, r.err)
		return r.n
	case <-time.After(timeout):
		t.Fatalf("no data within %s", timeout)
		return 0
	}
}

func dropSession(t *testing.T, s *session) {
	t.Helper()

	_ = s.conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.True(t, s.Wait(ctx), "session did not end after its transport was closed")
}

// A relay in required mode accepts only clients presenting a valid bound token and proof.
func TestClient_RequiredModeMatrix(t *testing.T) {
	ctx := context.Background()
	serverListenAddr := "127.0.0.1:51131"
	mgmtPub, mgmtKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	keys, err := peerauth.NewEd25519Keys([]ed25519.PublicKey{mgmtPub})
	require.NoError(t, err)
	serverCfg := newClientTestServerConfig(serverListenAddr)
	serverCfg.PeerAuth = server.PeerAuthConfig{
		Keys:      keys,
		Hostnames: []string{"127.0.0.1"},
		Required:  true,
		CheckTime: true,
	}
	srv, err := server.NewServer(serverCfg)
	require.NoError(t, err)
	go func() {
		_ = srv.Listen(server.ListenerConfig{Address: serverListenAddr})
	}()
	t.Cleanup(func() { _ = srv.Shutdown(ctx) })
	require.Eventually(t, func() bool {
		conn, err := net.Dial("tcp", serverListenAddr)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 5*time.Second, 20*time.Millisecond, "relay must start listening")

	issue := func(t *testing.T, expiry time.Time) (wgtypes.Key, ed25519.PrivateKey, []byte) {
		t.Helper()
		wgKey, err := wgtypes.GenerateKey()
		require.NoError(t, err)
		authPub, authPriv, err := ed25519.GenerateKey(rand.Reader)
		require.NoError(t, err)
		token, err := peerauth.IssueEd25519Token(mgmtKey, peerauth.Token{
			Expiry:  expiry,
			WGPub:   wgKey.PublicKey(),
			AuthPub: authPub,
		})
		require.NoError(t, err)
		return wgKey, authPriv, token
	}
	connect := func(t *testing.T, wgKey wgtypes.Key, authPriv ed25519.PrivateKey, token []byte) error {
		t.Helper()
		store := &hmac.TokenStore{}
		require.NoError(t, store.UpdateAuthToken(token))
		c := NewClient(serverCfg.ExposedAddress, store, wgKey.PublicKey().String(), iface.DefaultMTU)
		c.authKey = authPriv
		cErr := c.Connect(ctx)
		if cErr == nil {
			_ = c.Close()
		}
		return cErr
	}

	// Legacy client without a bound token is refused.
	legacy := NewClient(serverCfg.ExposedAddress, hmacTokenStore, "legacy-peer", iface.DefaultMTU)
	require.Error(t, legacy.Connect(ctx), "a client without credentials must be refused in required mode")

	wgKey, authPriv, token := issue(t, time.Now().Add(time.Hour))
	require.NoError(t, connect(t, wgKey, authPriv, token), "valid bound token must connect")

	// Token signed by an unknown management key is refused.
	_, evilMgmtKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	evilToken, err := peerauth.IssueEd25519Token(evilMgmtKey, peerauth.Token{
		Expiry:  time.Now().Add(time.Hour),
		WGPub:   wgKey.PublicKey(),
		AuthPub: authPriv.Public().(ed25519.PublicKey),
	})
	require.NoError(t, err)
	require.Error(t, connect(t, wgKey, authPriv, evilToken), "token from an unknown signer must be refused")

	// Expired token is refused.
	expiredWg, expiredAuth, expiredToken := issue(t, time.Now().Add(-time.Hour))
	require.Error(t, connect(t, expiredWg, expiredAuth, expiredToken), "expired token must be refused")

	// Wrong hostname in the proof is refused once hostnames are listed.
	// Wrong-hostname proofs are covered at the handshake level in relay/server tests: a real
	// client always signs the hostname it dials.
}

func writeTLSPair(t *testing.T, dir string, cert tls.Certificate, name string) (string, string) {
	t.Helper()
	var certPEM []byte
	for _, der := range cert.Certificate {
		certPEM = append(certPEM, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	keyDER, err := x509.MarshalECPrivateKey(cert.PrivateKey.(*ecdsa.PrivateKey))
	require.NoError(t, err)
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	certFile := filepath.Join(dir, name+".pem")
	keyFile := filepath.Join(dir, name+".key")
	require.NoError(t, os.WriteFile(certFile, certPEM, 0o600))
	require.NoError(t, os.WriteFile(keyFile, keyPEM, 0o600))
	return certFile, keyFile
}

// TestClient_MTLSAndPeerAuthRequired runs a real relay server that both
// verifies client certificates and requires peer-auth tokens, and connects a
// real client presenting both. The client TLS trust root comes from
// SSL_CERT_FILE, which TestMain points at the test CA before any TLS use.
func TestClient_MTLSAndPeerAuthRequired(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if testCACert == nil {
		t.Skip("test CA was not prepared in TestMain")
	}
	serverCert := issueTestServerCert(t, testCACert, testCAKey)
	clientCert := issueTestClientCert(t, testCACert, testCAKey, "agent")
	certFile, keyFile := writeTLSPair(t, dir, clientCert, "agent")

	reloader, err := tlspolicy.NewClientCertificateReloader(certFile, keyFile)
	require.NoError(t, err)
	tlspolicy.SetClientCertificateReloader(reloader)
	t.Cleanup(func() { tlspolicy.SetClientCertificateReloader(nil) })

	serverListenAddr := "127.0.0.1:51132"
	mgmtPub, mgmtKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	keys, err := peerauth.NewEd25519Keys([]ed25519.PublicKey{mgmtPub})
	require.NoError(t, err)

	pool := x509.NewCertPool()
	pool.AddCert(testCACert)
	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{serverCert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    pool,
		MinVersion:   tls.VersionTLS13,
	}
	serverCfg := newClientTestServerConfig(serverListenAddr)
	serverCfg.TLSSupport = true
	serverCfg.ExposedAddress = "rels://" + serverListenAddr
	serverCfg.PeerAuth = server.PeerAuthConfig{
		Keys:      keys,
		Hostnames: []string{"127.0.0.1"},
		Required:  true,
	}
	srv, err := server.NewServer(serverCfg)
	require.NoError(t, err)
	go func() {
		_ = srv.Listen(server.ListenerConfig{Address: serverListenAddr, TLSConfig: tlsCfg})
	}()
	t.Cleanup(func() { _ = srv.Shutdown(ctx) })
	require.Eventually(t, func() bool {
		conn, err := net.Dial("tcp", serverListenAddr)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 5*time.Second, 20*time.Millisecond, "relay must start listening")

	wgKey, err := wgtypes.GenerateKey()
	require.NoError(t, err)
	authPub, authPriv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	token, err := peerauth.IssueEd25519Token(mgmtKey, peerauth.Token{
		Expiry:  time.Now().Add(time.Hour),
		WGPub:   wgKey.PublicKey(),
		AuthPub: authPub,
	})
	require.NoError(t, err)
	store := &hmac.TokenStore{}
	require.NoError(t, store.UpdateAuthToken(token))

	c := NewClient(serverCfg.ExposedAddress, store, wgKey.PublicKey().String(), iface.DefaultMTU)
	c.authKey = authPriv
	require.NoError(t, c.Connect(ctx), "a client with a certificate and a valid token must connect")
	_ = c.Close()

	// Without the process-wide certificate the same token cannot even pass TLS.
	tlspolicy.SetClientCertificateReloader(nil)
	bare := NewClient(serverCfg.ExposedAddress, store, wgKey.PublicKey().String(), iface.DefaultMTU)
	bare.authKey = authPriv
	require.Error(t, bare.Connect(ctx), "without a client certificate the TLS handshake must fail")
}

func issueTestServerCert(t *testing.T, ca *x509.Certificate, caKey *ecdsa.PrivateKey) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	require.NoError(t, err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func issueTestClientCert(t *testing.T, ca *x509.Certificate, caKey *ecdsa.PrivateKey, cn string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(3),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	require.NoError(t, err)
	leaf, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

// issueTestCA2 writes a test CA certificate into dir and returns its PEM
// path plus the private key. Used by TestMain where no testing.T exists.
var (
	testCACert *x509.Certificate
	testCAKey  *ecdsa.PrivateKey
)

func issueTestCA2(dir string) (string, *x509.Certificate, *ecdsa.PrivateKey) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", nil, nil
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return "", nil, nil
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return "", nil, nil
	}
	caFile := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		return "", nil, nil
	}
	return caFile, cert, key
}

// TestClient_PeerAuthCertMode runs a real relay server in the peer-auth client
// certificate mode: the TLS handshake itself authenticates the peer through
// the token inside its self-signed certificate, before any relay message.
func TestClient_PeerAuthCertMode(t *testing.T) {
	if testCACert == nil {
		t.Skip("test CA was not prepared in TestMain")
	}
	ctx := context.Background()
	serverCert := issueTestServerCert(t, testCACert, testCAKey)

	serverListenAddr := "127.0.0.1:51133"
	mgmtPub, mgmtKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	keys, err := peerauth.NewEd25519Keys([]ed25519.PublicKey{mgmtPub})
	require.NoError(t, err)

	pool := x509.NewCertPool()
	pool.AddCert(testCACert)
	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{serverCert},
		MinVersion:   tls.VersionTLS13,
	}
	_, err = tlspolicy.ConfigureClientAuth(tlsCfg, tlspolicy.ClientCertOptions{
		Mode:         tlspolicy.ClientCertPeerAuth,
		PeerAuthKeys: keys,
	})
	require.NoError(t, err)

	serverCfg := newClientTestServerConfig(serverListenAddr)
	serverCfg.TLSSupport = true
	serverCfg.ExposedAddress = "rels://" + serverListenAddr
	serverCfg.PeerAuth = server.PeerAuthConfig{
		Keys:      keys,
		Hostnames: []string{"127.0.0.1"},
		Required:  true,
	}
	srv, err := server.NewServer(serverCfg)
	require.NoError(t, err)
	go func() {
		_ = srv.Listen(server.ListenerConfig{Address: serverListenAddr, TLSConfig: tlsCfg})
	}()
	t.Cleanup(func() { _ = srv.Shutdown(ctx) })
	require.Eventually(t, func() bool {
		conn, err := net.Dial("tcp", serverListenAddr)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 5*time.Second, 20*time.Millisecond, "relay must start listening")

	t.Cleanup(func() { peercert.Shared.Clear() })

	connect := func(wgKey wgtypes.Key, authPriv ed25519.PrivateKey, token []byte) error {
		store := &hmac.TokenStore{}
		require.NoError(t, store.UpdateAuthToken(token))
		c := NewClient(serverCfg.ExposedAddress, store, wgKey.PublicKey().String(), iface.DefaultMTU)
		c.authKey = authPriv
		cErr := c.Connect(ctx)
		if cErr == nil {
			_ = c.Close()
		}
		return cErr
	}

	wgKey, err := wgtypes.GenerateKey()
	require.NoError(t, err)
	authPub, authPriv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	token, err := peerauth.IssueEd25519Token(mgmtKey, peerauth.Token{
		Expiry:  time.Now().Add(time.Hour),
		WGPub:   wgKey.PublicKey(),
		AuthPub: authPub,
	})
	require.NoError(t, err)

	// The client presents the peer-auth certificate automatically: token and
	// key are all it needs, nothing is configured.
	require.NoError(t, connect(wgKey, authPriv, token), "a peer with a token must pass the TLS layer and connect")

	// A legacy client without a token presents no certificate and fails the
	// TLS handshake already, before any relay message.
	peercert.Shared.Clear()
	legacy := NewClient(serverCfg.ExposedAddress, hmacTokenStore, "legacy-peer", iface.DefaultMTU)
	require.Error(t, legacy.Connect(ctx), "a client without a certificate must fail the TLS handshake")

	// A stranger presenting a self-signed certificate without a valid token
	// fails the TLS handshake as well.
	strangerStore := &hmac.TokenStore{}
	require.NoError(t, strangerStore.UpdateAuthToken(token))
	stranger := NewClient(serverCfg.ExposedAddress, strangerStore, "stranger", iface.DefaultMTU)
	_, wrongKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	stranger.authKey = wrongKey
	require.Error(t, stranger.Connect(ctx), "a certificate whose key the token does not bind must fail the handshake")
}

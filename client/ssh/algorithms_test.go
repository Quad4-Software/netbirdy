//go:build !js

package ssh

import (
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	gossh "golang.org/x/crypto/ssh"
)

func sshTestPipe(t *testing.T, clientConfig *gossh.ClientConfig, server *gossh.ServerConfig) (*gossh.Client, error) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()

	serverDone := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverDone <- err
			return
		}
		serverConn, chans, reqs, err := gossh.NewServerConn(conn, server)
		if err != nil {
			serverDone <- err
			return
		}
		go gossh.DiscardRequests(reqs)
		go func() {
			for ch := range chans {
				_ = ch.Reject(gossh.UnknownChannelType, "test")
			}
		}()
		serverDone <- nil
		_ = serverConn.Close()
	}()

	client, clientErr := gossh.Dial("tcp", listener.Addr().String(), clientConfig)
	if clientErr != nil {
		select {
		case serverErr := <-serverDone:
			if serverErr != nil {
				return nil, serverErr
			}
		case <-time.After(3 * time.Second):
			return nil, clientErr
		}
		return nil, clientErr
	}
	return client, nil
}

func testSSHConfigs(t *testing.T) (*gossh.ClientConfig, *gossh.ServerConfig) {
	t.Helper()
	pem, err := GeneratePrivateKey(ED25519)
	require.NoError(t, err)
	signer, err := gossh.ParsePrivateKey(pem)
	require.NoError(t, err)

	server := &gossh.ServerConfig{
		NoClientAuth: true,
	}
	server.AddHostKey(signer)
	ApplySecureServerConfig(server)

	client := &gossh.ClientConfig{
		User:            "test",
		HostKeyCallback: gossh.InsecureIgnoreHostKey(), //nolint:gosec // loopback test key
	}
	ApplySecureClientConfig(client)
	return client, server
}

func TestSSHNegotiatesMLKEMHybridKeyExchange(t *testing.T) {
	clientConfig, serverConfig := testSSHConfigs(t)
	client, err := sshTestPipe(t, clientConfig, serverConfig)
	if err == nil {
		defer client.Close()
		algorithms := client.Conn.(gossh.AlgorithmsConnMetadata).Algorithms()
		assert.Equal(t, gossh.KeyExchangeMLKEM768X25519, algorithms.KeyExchange)
		return
	}
	// NewClientConn returns before authentication completes on some errors. A
	// nil client means the handshake itself failed.
	require.NoError(t, err)
}

func TestSSHRefusesSHA1OnlyKeyExchange(t *testing.T) {
	clientConfig, serverConfig := testSSHConfigs(t)
	clientConfig.KeyExchanges = []string{gossh.InsecureKeyExchangeDH14SHA1}
	client, err := sshTestPipe(t, clientConfig, serverConfig)
	if client != nil {
		_ = client.Close()
	}
	require.Error(t, err)
}

func TestSSHAvoidsWeakAlgorithms(t *testing.T) {
	clientConfig, _ := testSSHConfigs(t)
	assert.NotContains(t, clientConfig.KeyExchanges, gossh.InsecureKeyExchangeDH1SHA1)
	assert.NotContains(t, clientConfig.KeyExchanges, gossh.InsecureKeyExchangeDH14SHA1)
	assert.NotContains(t, clientConfig.HostKeyAlgorithms, gossh.KeyAlgoRSA)
	assert.NotContains(t, clientConfig.Ciphers, gossh.InsecureCipherAES128CBC)
	assert.NotContains(t, clientConfig.MACs, gossh.HMACSHA1)
}

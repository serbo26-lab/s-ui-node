package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodehost"
	"golang.org/x/crypto/ssh"
)

func hostOperation(ctx context.Context, client *ssh.Client, operation string, input any) ([]byte, error) {
	body, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	return hostStream(ctx, client, operation, bytes.NewReader(body))
}

func hostStream(ctx context.Context, client *ssh.Client, operation string, input io.Reader) ([]byte, error) {
	session, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	defer session.Close()
	stop := context.AfterFunc(ctx, func() { _ = session.Close() })
	defer stop()
	var output limitedBuffer
	session.Stdin, session.Stdout, session.Stderr = input, &output, io.Discard
	if err := session.Run(nodehost.Prefix + operation); err != nil {
		return nil, errors.New("node_host_operation_failed")
	}
	return output.Bytes(), nil
}

// Every SSH channel invokes the one fixed control selector. No direct-tcpip or
// server-selected target address is permitted by the operational key.
func hostControlDial(client *ssh.Client) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		session, err := client.NewSession()
		if err != nil {
			return nil, err
		}
		local, remote := net.Pipe()
		session.Stdin, session.Stdout, session.Stderr = remote, remote, io.Discard
		if err := session.Start(nodehost.Prefix + "control"); err != nil {
			session.Close()
			local.Close()
			remote.Close()
			return nil, err
		}
		go func() { _ = session.Wait(); remote.Close(); session.Close() }()
		// Dial cancellation covers channel establishment only. HTTP owns later
		// deadlines through the net.Pipe connection.
		if err := ctx.Err(); err != nil {
			local.Close()
			remote.Close()
			session.Close()
			return nil, err
		}
		return &hostConnection{Conn: local, remote: remote, session: session}, nil
	}
}

type hostConnection struct {
	net.Conn
	remote  net.Conn
	session *ssh.Session
}

func (c *hostConnection) Close() error {
	return errors.Join(c.Conn.Close(), c.remote.Close(), c.session.Close())
}

func uploadManagedAgent(ctx context.Context, client *ssh.Client, path, digest string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return err
	}
	header, err := json.Marshal(nodehost.UploadRequest{Digest: digest, Size: stat.Size()})
	if err != nil {
		return err
	}
	return compressedAgentStream(file, func(compressed io.Reader) error {
		_, err := hostStream(ctx, client, "upload", io.MultiReader(bytes.NewReader(append(header, '\n')), compressed))
		return err
	})
}

func verifyHostHelper(ctx context.Context, client *ssh.Client, installation model.NodeInstallation) error {
	body, err := hostOperation(ctx, client, "info", struct{}{})
	if err != nil {
		return err
	}
	var info struct {
		Protocol    int
		ID          uint
		Owner       string
		ControlPort int    `json:"control_port"`
		BootstrapID string `json:"bootstrap_id"`
	}
	if json.Unmarshal(body, &info) != nil || info.Protocol != 1 || info.ID != installation.NodeId || info.Owner != installation.OwnerID || info.ControlPort != installation.ControlPort || info.BootstrapID != installation.BootstrapID {
		return errors.New("node_host_identity_mismatch")
	}
	return nil
}

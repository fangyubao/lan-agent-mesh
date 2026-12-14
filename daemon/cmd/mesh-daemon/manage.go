package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/config"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/gateway"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func announce(ctx context.Context, c gateway.Client, id string) {
	name := os.Getenv("MESH_AGENT_NAME")
	if name == "" {
		name = id
	}
	data := map[string]any{"id": id, "name": name, "runtime": "mcp-stdio"}
	if caps := os.Getenv("MESH_AGENT_CAPABILITIES"); caps != "" {
		data["capabilities"] = strings.Split(caps, ",")
	}
	b, _ := json.Marshal(data)
	for ctx.Err() == nil {
		attempt, cancel := context.WithTimeout(ctx, 4*time.Second)
		_, err := c.Call(attempt, "mesh.agent.heartbeat", b)
		cancel()
		pause := 40 * time.Second
		if err != nil {
			pause = 5 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}
func setup(args []string) error {
	f := flag.NewFlagSet("setup", flag.ContinueOnError)
	ip := f.String("ip", "", "local IP address to listen on")
	port := f.Int("port", 47831, "HTTPS port")
	name := f.String("name", "", "device name")
	if err := f.Parse(args); err != nil {
		return err
	}
	addr := net.ParseIP(*ip)
	if addr == nil || (!addr.IsLoopback() && !addr.IsPrivate()) || *port < 1 || *port > 65535 || len(*name) > 160 {
		return errors.New("specify -ip with a local private IP, a valid port and a short device name")
	}
	path, err := filepath.Abs(defaultConfigPath())
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		return errors.New("configuration already exists; choose a fresh MESH_CONFIG path to create a separate node")
	}
	cfg, err := config.Default()
	if err != nil {
		return err
	}
	if strings.TrimSpace(*name) != "" {
		cfg.NodeName = strings.TrimSpace(*name)
	}
	cfg.ShareTopology = true
	cfg.ListenAddr = net.JoinHostPort(addr.String(), fmt.Sprint(*port))
	cfg.AdvertiseURL = "https://" + cfg.ListenAddr
	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return err
	}
	defer ln.Close()
	dir := filepath.Join(filepath.Dir(path), cfg.NodeID)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	cfg.StateDir = filepath.Join(dir, "state")
	cfg.TLSCertFile = filepath.Join(dir, "node.pem")
	cfg.TLSCAFile = cfg.TLSCertFile
	cfg.TLSKeyFile = filepath.Join(dir, "key.pem")
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 126))
	if err != nil {
		return err
	}
	ski := sha256.Sum256(pub)
	cert := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: cfg.NodeID}, NotBefore: time.Now().Add(-5 * time.Minute), NotAfter: time.Now().AddDate(3, 0, 0), IPAddresses: []net.IP{addr}, SubjectKeyId: ski[:20], AuthorityKeyId: ski[:20], BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		return err
	}
	priv, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if err = os.WriteFile(cfg.TLSKeyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: priv}), 0600); err != nil {
		return err
	}
	if err = os.WriteFile(cfg.TLSCertFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		return err
	}
	if err = cfg.Save(path); err != nil {
		return err
	}
	fmt.Printf("%s %s %s\n", cfg.NodeID, cfg.AdvertiseURL, path)
	return nil
}

func manage(args []string) error {
	if args[0] == "setup" {
		return setup(args[1:])
	}
	c, err := client()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if args[0] == "device" {
		if len(args) != 2 {
			return errors.New("device invite | device add (paste invitation on stdin)")
		}
		switch args[1] {
		case "invite":
			data, err := c.Request(ctx, "POST", "/v1/devices/invite", nil)
			if err != nil {
				return err
			}
			var out struct {
				Invite string `json:"invite"`
			}
			if err = json.Unmarshal(data, &out); err != nil {
				return err
			}
			fmt.Println(out.Invite)
			return nil
		case "add":
			if stat, e := os.Stdin.Stat(); e == nil && stat.Mode()&os.ModeCharDevice != 0 {
				fmt.Fprintln(os.Stderr, "Paste invitation, then press Enter:")
			}
			line, err := bufio.NewReader(io.LimitReader(os.Stdin, 50000)).ReadString('\n')
			if err != nil && err != io.EOF {
				return err
			}
			b, _ := json.Marshal(map[string]string{"invite": strings.TrimSpace(line)})
			ctx2, stop := context.WithTimeout(context.Background(), 12*time.Second)
			defer stop()
			res, err := c.Request(ctx2, "POST", "/v1/devices/add", b)
			if err == nil {
				fmt.Print(string(res))
			}
			return err
		}
		return errors.New("device invite | device add")
	}
	data, err := c.Request(ctx, "GET", "/v1/topology", nil)
	if err != nil {
		return err
	}
	if len(args) > 1 && args[1] == "-json" {
		fmt.Print(string(data))
		return nil
	}
	var out struct {
		Sharing bool
		Nodes   []struct {
			ID          string `json:"node_id"`
			Name, Route string
			Path        []string
			Agents      []struct {
				Name, ID, Runtime string
				Online            bool
			}
		}
	}
	if err = json.Unmarshal(data, &out); err != nil {
		return err
	}
	if !out.Sharing {
		fmt.Println("Local only. Use setup on a new node to enable topology sharing.")
	}
	for _, n := range out.Nodes {
		fmt.Printf("%s  %s  [%s]  %s\n", n.Name, n.ID, n.Route, strings.Join(n.Path, " -> "))
		for _, a := range n.Agents {
			state := "offline"
			if a.Online {
				state = "online"
			}
			fmt.Printf("  - %s  (%s)  %s  %s\n", a.Name, a.ID, a.Runtime, state)
		}
	}
	return nil
}

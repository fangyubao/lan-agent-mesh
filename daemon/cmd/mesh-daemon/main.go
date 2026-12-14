package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/config"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/gateway"
	"github.com/lan-agent-mesh/lan-agent-mesh/daemon/internal/server"
)

var version = gateway.Version

func main() {
	if len(os.Args) > 1 {
		cmd := os.Args[1]
		if cmd == "daemon" {
			os.Args = append(os.Args[:1], os.Args[2:]...)
		} else if !strings.HasPrefix(cmd, "-") || cmd == "-h" || cmd == "--help" {
			if err := runClient(os.Args[1:]); err != nil {
				log.Fatal(err)
			}
			return
		}
	}
	defaultConfig := defaultConfigPath()
	configPath := flag.String("config", defaultConfig, "path to mesh config JSON")
	printToken := flag.Bool("print-local-token", false, "print the local MCP API token and exit")
	desktop := flag.Bool("desktop", false, "stop when the owning desktop closes its input pipe")
	showVersion := flag.Bool("version", false, "print version")
	flag.Parse()
	if *showVersion {
		fmt.Println("mesh-daemon", version)
		return
	}

	cfg, created, err := config.LoadOrCreate(*configPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	if created {
		fmt.Printf("Created initial config: %s\n", *configPath)
		fmt.Println("Edit this file to configure trusted peers and shared directories.")
	}
	if *printToken {
		fmt.Println(cfg.LocalAPIToken)
		return
	}

	svc, err := server.New(cfg)
	if err != nil {
		log.Fatalf("initialize daemon: %v", err)
	}
	log.Printf("LAN Agent Mesh %s starting: node=%s name=%q listen=%s", version, cfg.NodeID, cfg.NodeName, cfg.ListenAddr)
	log.Printf("Configured peers: %d | shared directories: %d", len(cfg.Peers), len(cfg.Shares))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go svc.RunMaintenance(ctx)
	svc.RunAdapters(ctx)
	httpServer := &http.Server{
		Addr: cfg.ListenAddr, Handler: svc.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	secure := cfg.TLSCertFile != "" && cfg.TLSKeyFile != ""
	if !secure && len(cfg.Peers) > 0 && !cfg.AllowInsecurePeerHTTP {
		log.Fatal("refusing to start with configured peers but no TLS; configure tls_cert_file/tls_key_file or explicitly enable allow_insecure_peer_http for isolated development")
	}
	// MeshDesk holds the write end for the lifetime of its main window. A broken
	// pipe also shuts down a desktop-owned daemon if the UI crashes.
	stopped := make(chan struct{})
	if *desktop {
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			cancel()
			grace, stop := context.WithTimeout(context.Background(), 3*time.Second)
			defer stop()
			if err := httpServer.Shutdown(grace); err != nil {
				_ = httpServer.Close()
			}
			close(stopped)
		}()
	}
	if secure {
		log.Printf("TLS enabled for peer and local API traffic")
		err = httpServer.ListenAndServeTLS(cfg.TLSCertFile, cfg.TLSKeyFile)
	} else {
		log.Printf("WARNING: HTTP mode is unencrypted; use only for local development or explicitly isolated test LANs")
		err = httpServer.ListenAndServe()
	}
	if !*desktop || err != http.ErrServerClosed {
		log.Fatal(err)
	}
	<-stopped
}

func defaultConfigPath() string {
	if p := os.Getenv("MESH_CONFIG"); p != "" {
		return p
	}
	if appData := os.Getenv("APPDATA"); appData != "" {
		return filepath.Join(appData, "LANAgentMesh", "config.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "mesh-config.json"
	}
	return filepath.Join(home, ".config", "lan-agent-mesh", "config.json")
}

package main

import (
	"context"
	"flag"
	"fmt"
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
	go svc.RunMaintenance(context.Background())
	svc.RunAdapters(context.Background())
	httpServer := &http.Server{
		Addr: cfg.ListenAddr, Handler: svc.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	if cfg.TLSCertFile != "" && cfg.TLSKeyFile != "" {
		log.Printf("TLS enabled for peer and local API traffic")
		log.Fatal(httpServer.ListenAndServeTLS(cfg.TLSCertFile, cfg.TLSKeyFile))
	}
	if len(cfg.Peers) > 0 && !cfg.AllowInsecurePeerHTTP {
		log.Fatal("refusing to start with configured peers but no TLS; configure tls_cert_file/tls_key_file or explicitly enable allow_insecure_peer_http for isolated development")
	}
	log.Printf("WARNING: HTTP mode is unencrypted; use only for local development or explicitly isolated test LANs")
	log.Fatal(httpServer.ListenAndServe())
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

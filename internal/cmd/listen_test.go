package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/futuretea/rancher-mcp-server/pkg/core/config"
	"github.com/spf13/viper"
)

func TestHTTPListenConfiguration(t *testing.T) {
	for _, tt := range []struct {
		name, fileListen, envListen, want string
		flags                             []string
		wantErr                           bool
	}{
		{name: "default", want: "127.0.0.1:8080"},
		{name: "file", fileListen: "mcp.internal", want: "mcp.internal:8080"},
		{name: "environment", fileListen: "localhost", envListen: "::1", want: "[::1]:8080"},
		{name: "flag", fileListen: "localhost", envListen: "::1", flags: []string{"--listen", "0.0.0.0"}, want: "0.0.0.0:8080"},
		{name: "empty flag", flags: []string{"--listen="}, wantErr: true},
		{name: "blank environment", fileListen: "localhost", envListen: "  ", wantErr: true},
		{name: "YAML null uses default", fileListen: " ", want: "127.0.0.1:8080"},
		{name: "empty YAML string", fileListen: "''", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			t.Setenv("RANCHER_MCP_LISTEN", tt.envListen)
			if tt.envListen == "" {
				if err := os.Unsetenv("RANCHER_MCP_LISTEN"); err != nil {
					t.Fatal(err)
				}
			}
			var path string
			if tt.fileListen != "" {
				path = filepath.Join(t.TempDir(), "config.yaml")
				if err := os.WriteFile(path, []byte("listen: "+tt.fileListen+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := NewMCPServer(IOStreams{})
			args := []string{"--port", "8080"}
			args = append(args, tt.flags...)
			if err := cmd.ParseFlags(args); err != nil {
				t.Fatal(err)
			}
			if err := bindFlags(cmd); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.LoadConfig(path)
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "listen must be set") {
					t.Fatalf("expected an empty listen host error, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.GetPortString(); got != tt.want {
				t.Errorf("listen address = %q, want %q", got, tt.want)
			}
		})
	}
}

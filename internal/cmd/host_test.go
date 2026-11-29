package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/futuretea/rancher-mcp-server/pkg/core/config"
	"github.com/spf13/viper"
)

func TestHTTPHostConfiguration(t *testing.T) {
	for _, tt := range []struct {
		name, fileHost, envHost, flagHost, want string
	}{
		{name: "default", want: "127.0.0.1:8080"},
		{name: "file", fileHost: "localhost", want: "localhost:8080"},
		{name: "environment", fileHost: "localhost", envHost: "::1", want: "[::1]:8080"},
		{name: "flag", fileHost: "localhost", envHost: "::1", flagHost: "0.0.0.0", want: "0.0.0.0:8080"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			t.Setenv("RANCHER_MCP_HOST", tt.envHost)
			if tt.envHost == "" {
				if err := os.Unsetenv("RANCHER_MCP_HOST"); err != nil {
					t.Fatal(err)
				}
			}
			var path string
			if tt.fileHost != "" {
				path = filepath.Join(t.TempDir(), "config.yaml")
				if err := os.WriteFile(path, []byte("host: "+tt.fileHost+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := NewMCPServer(IOStreams{})
			args := []string{"--port", "8080"}
			if tt.flagHost != "" {
				args = append(args, "--host", tt.flagHost)
			}
			if err := cmd.ParseFlags(args); err != nil {
				t.Fatal(err)
			}
			if err := bindFlags(cmd); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.LoadConfig(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.GetPortString(); got != tt.want {
				t.Errorf("listen address = %q, want %q", got, tt.want)
			}
		})
	}
}

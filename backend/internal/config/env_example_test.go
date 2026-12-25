package config

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

// Compose and the Apple container script pass the whole .env file to the
// gateway, so an untouched copy of the sample must not change any default.
func TestEnvExampleKeepsTheDefaults(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("CONFIG_FILE", "")
	defaults := loadFlatConfig(t)

	file, err := os.Open(filepath.Join("..", "..", "..", "deploy", ".env.example"))
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	set := 0
	for lines := bufio.NewScanner(file); lines.Scan(); {
		key, value, found := strings.Cut(lines.Text(), "=")
		if !found || value == "" || strings.HasPrefix(key, "#") {
			continue
		}
		t.Setenv(key, value)
		set++
	}
	require.Greater(t, set, 50)
	sample := loadFlatConfig(t)

	// The sample raises these limits on purpose. A random key fills in for the
	// empty TOTP_ENCRYPTION_KEY on every load.
	intentional := []string{
		"Gateway.MaxConnsPerHost", "Gateway.MaxIdleConns", "Gateway.MaxIdleConnsPerHost",
		"Redis.MinIdleConns", "Redis.PoolSize", "Totp.EncryptionKey",
	}
	for _, name := range intentional {
		require.Contains(t, sample, name)
		delete(defaults, name)
		delete(sample, name)
	}
	require.Equal(t, defaults, sample)
}

// Operators copy config.example.yaml and edit a few lines, so every other line
// takes effect as written.
func TestConfigExampleKeepsTheDefaults(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("CONFIG_FILE", "")
	defaults := loadFlatConfig(t)
	t.Setenv("CONFIG_FILE", filepath.Join("..", "..", "..", "deploy", "config.example.yaml"))
	sample := loadFlatConfig(t)

	intentional := map[string]string{
		"Database.Password":                     "a placeholder to replace",
		"LinuxDo.UsePKCE":                       "safer than the default",
		"OIDC.UsePKCEExplicit":                  "records that the file sets the value",
		"OIDC.ValidateIDTokenExplicit":          "records that the file sets the value",
		"Security.TrustForwardedIPForAPIKeyACL": "safer than the default, which exists for old installs",
		"Server.TrustedProxies":                 "a proxy on the same machine",
		"Totp.EncryptionKey":                    "random on every load while empty",
	}
	for name, reason := range intentional {
		require.NotEqual(t, defaults[name], sample[name], "%s no longer differs (%s)", name, reason)
		delete(defaults, name)
		delete(sample, name)
	}
	require.Equal(t, defaults, sample)
}

func loadFlatConfig(t *testing.T) map[string]string {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	cfg, err := LoadForBootstrap()
	require.NoError(t, err)
	encoded, err := json.Marshal(cfg)
	require.NoError(t, err)
	var tree map[string]any
	require.NoError(t, json.Unmarshal(encoded, &tree))

	flat := map[string]string{}
	var walk func(prefix string, value any)
	walk = func(prefix string, value any) {
		if branch, ok := value.(map[string]any); ok && len(branch) > 0 {
			for key, child := range branch {
				walk(strings.TrimPrefix(prefix+"."+key, "."), child)
			}
			return
		}
		leaf, err := json.Marshal(value)
		require.NoError(t, err)
		flat[prefix] = string(leaf)
	}
	walk("", tree)
	return flat
}

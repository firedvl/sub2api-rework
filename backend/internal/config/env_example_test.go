package config

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

// Compose and the Apple container script pass the whole .env file to the
// gateway, so an untouched copy of the sample must not change any default.
func TestEnvExampleKeepsTheDefaults(t *testing.T) {
	isolateExampleConfig(t)
	defaults := loadFlatConfig(t)

	file, err := os.Open(filepath.Join("..", "..", "..", "deploy", ".env.example"))
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	set := 0
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		key, value, found := strings.Cut(lines.Text(), "=")
		if !found || value == "" || strings.HasPrefix(key, "#") {
			continue
		}
		t.Setenv(key, value)
		set++
	}
	require.NoError(t, lines.Err())
	require.Greater(t, set, 50)
	sample := loadFlatConfig(t)

	// The sample raises these limits on purpose. A random key fills in for the
	// empty TOTP_ENCRYPTION_KEY on every load.
	intentional := []string{
		"Gateway.MaxConnsPerHost", "Gateway.MaxIdleConns", "Gateway.MaxIdleConnsPerHost",
		"Redis.MinIdleConns", "Redis.PoolSize", "Totp.EncryptionKey",
	}
	for _, name := range intentional {
		_, ok := sample[name]
		require.True(t, ok, "missing configuration field %s", name)
		delete(defaults, name)
		delete(sample, name)
	}
	checkExampleDefaults(t, defaults, sample)
}

// Operators copy config.example.yaml and edit a few lines, so every other line
// takes effect as written.
func TestConfigExampleKeepsTheDefaults(t *testing.T) {
	isolateExampleConfig(t)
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
		require.True(t, defaults[name] != sample[name], "%s no longer differs (%s)", name, reason)
		delete(defaults, name)
		delete(sample, name)
	}
	checkExampleDefaults(t, defaults, sample)
}

func isolateExampleConfig(t *testing.T) {
	t.Helper()
	empty := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(empty, []byte("{}\n"), 0600))
	// Setenv records the old value for cleanup. Some options distinguish an
	// empty variable from an absent one, so remove each variable completely.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if key != "" {
			t.Setenv(key, "")
			require.NoError(t, os.Unsetenv(key))
		}
	}
	// An empty DATA_DIR alone still allows fallback to a system config.
	t.Setenv("CONFIG_FILE", empty)
}

func checkExampleDefaults(t *testing.T, defaults, sample map[string]string) {
	t.Helper()
	// A whole-map diff would also print passwords and generated keys.
	var changed []string
	for name, value := range defaults {
		if actual, ok := sample[name]; !ok || actual != value {
			changed = append(changed, name)
		}
	}
	for name := range sample {
		if _, ok := defaults[name]; !ok {
			changed = append(changed, name)
		}
	}
	slices.Sort(changed)
	require.Empty(t, changed, "sample changes these defaults")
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

package setup

import (
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

type pipeDialer struct{ conn net.Conn }

func (d pipeDialer) Dial(string, string) (net.Conn, error) { return d.conn, nil }
func (d pipeDialer) DialTimeout(string, string, time.Duration) (net.Conn, error) {
	return d.conn, nil
}

// startupParameters returns what the PostgreSQL driver sends first for a connection string.
func startupParameters(t *testing.T, dsn string) map[string]string {
	t.Helper()
	client, server := net.Pipe()
	defer func() { _ = server.Close() }()
	go func() { _, _ = pq.DialOpen(pipeDialer{client}, dsn) }()

	require.NoError(t, server.SetDeadline(time.Now().Add(5*time.Second)))
	var length uint32
	require.NoError(t, binary.Read(server, binary.BigEndian, &length))
	message := make([]byte, length-4)
	_, err := io.ReadFull(server, message)
	require.NoError(t, err)

	fields := strings.Split(string(message[4:]), "\x00")
	parameters := map[string]string{}
	for i := 0; i+1 < len(fields); i += 2 {
		parameters[fields[i]] = fields[i+1]
	}
	return parameters
}

// The driver reads "password= dbname=x" as the password "dbname=x" and then
// connects to a database named after the user.
func TestSetupConnectsToTheConfiguredDatabaseWithoutAPassword(t *testing.T) {
	cfg := &DatabaseConfig{Host: "db", Port: 5432, User: "owner", DBName: "gateway", SSLMode: "disable"}

	parameters := startupParameters(t, buildPostgresDSN(cfg, cfg.DBName))

	require.Equal(t, "owner", parameters["user"])
	require.Equal(t, "gateway", parameters["database"])
}

func TestSetupUsesTheConfiguredTimeZoneLikeTheGatewayDoes(t *testing.T) {
	cfg := &SetupConfig{
		Database: DatabaseConfig{Host: "db", Port: 5432, User: "owner", DBName: "gateway", SSLMode: "disable"},
		Timezone: "America/New_York",
	}

	parameters := startupParameters(t, cfg.postgresDSN())

	require.Equal(t, "gateway", parameters["database"])
	require.Equal(t, "America/New_York", parameters["TimeZone"])
}

func TestInstallKeepsTheAddressTheWizardIsServedOn(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("SERVER_HOST", "127.0.0.1")
	t.Setenv("SERVER_PORT", "9090")

	require.Equal(t, ServerConfig{Host: "127.0.0.1", Port: 9090, Mode: "release"}, ServerConfig{}.withDefaults())
	explicit := ServerConfig{Host: "0.0.0.0", Port: 7000, Mode: "debug"}
	require.Equal(t, explicit, explicit.withDefaults())
}

func TestInstallRejectsAnUnknownTimeZone(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("SKIP_SETUP", "")
	router := gin.New()
	RegisterRoutes(router)

	for _, zone := range []string{"Mars/Olympus", "Local", "../etc/passwd", "America/New York"} {
		body := `{
			"database": {"host": "db", "port": 5432, "user": "owner", "dbname": "gateway", "sslmode": "disable"},
			"redis": {"host": "redis", "port": 6379},
			"admin": {"email": "owner@example.com", "password": "synthetic-password"},
			"timezone": "` + zone + `"
		}`
		w := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/setup/install", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, request)

		require.Equal(t, http.StatusBadRequest, w.Code, zone)
		require.Contains(t, w.Body.String(), "time zone", zone)
	}
}

func TestWriteConfigFileKeepsTheChosenTimeZone(t *testing.T) {
	for chosen, want := range map[string]string{"America/New_York": "America/New_York", "": "Asia/Shanghai"} {
		t.Setenv("DATA_DIR", t.TempDir())
		require.NoError(t, writeConfigFile(&SetupConfig{Timezone: chosen}))

		data, err := os.ReadFile(GetConfigFilePath())
		require.NoError(t, err)
		var written struct {
			Timezone string `yaml:"timezone"`
		}
		require.NoError(t, yaml.Unmarshal(data, &written))
		require.Equal(t, want, written.Timezone)
	}
}

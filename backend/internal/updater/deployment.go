package updater

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/updatecontract"
)

const (
	defaultDeploymentImage = "weishaw/sub2api:latest"
	migrationQuery         = "SELECT COALESCE(MAX((regexp_match(filename, '^([0-9]+)'))[1]::int), 0) FROM schema_migrations"
)

type deploymentValidationError string

const (
	validationComposeFile            deploymentValidationError = "compose-file"
	validationEnvironmentFile        deploymentValidationError = "environment-file"
	validationRawComposeCommand      deploymentValidationError = "raw-compose-command"
	validationRawComposeJSON         deploymentValidationError = "raw-compose-json"
	validationManagedImage           deploymentValidationError = "managed-image"
	validationRenderedComposeCommand deploymentValidationError = "rendered-compose-command"
	validationRenderedComposeJSON    deploymentValidationError = "rendered-compose-json"
	validationApplicationService     deploymentValidationError = "application-service"
	validationDatabaseService        deploymentValidationError = "database-service"
	validationRedisService           deploymentValidationError = "redis-service"
	validationVolumesFrom            deploymentValidationError = "volumes-from"
	validationDockerSocket           deploymentValidationError = "docker-socket"
	validationNamedVolume            deploymentValidationError = "named-volume"
	validationUpdaterSocketAccess    deploymentValidationError = "updater-socket-access"
	validationInternal               deploymentValidationError = "internal"
)

func (e deploymentValidationError) Error() string { return string(e) }

type composeDocument struct {
	Name     string                     `json:"name"`
	Services map[string]json.RawMessage `json:"services"`
	Volumes  map[string]json.RawMessage `json:"volumes"`
}

type renderedComposeService struct {
	Image       string                 `json:"image"`
	Environment json.RawMessage        `json:"environment"`
	GroupAdd    []string               `json:"group_add"`
	Volumes     []renderedComposeMount `json:"volumes"`
	VolumesFrom []string               `json:"volumes_from"`
}

type renderedComposeMount struct {
	Type   string `json:"type"`
	Source string `json:"source"`
	Target string `json:"target"`
}

type renderedComposeVolume struct {
	Name       string            `json:"name"`
	DriverOpts map[string]string `json:"driver_opts"`
}

type inspectedDockerVolume struct {
	Driver  string            `json:"Driver"`
	Options map[string]string `json:"Options"`
}

func (s *Service) preflight(ctx context.Context, manifest *updatecontract.Manifest, requireApplicationHealth bool) (int, error) {
	if err := s.validateDeploymentFiles(ctx); err != nil {
		return 0, safeDeploymentValidationError(err)
	}
	if err := s.checkSpaceAt(s.policy.DeploymentDirectory); err != nil {
		return 0, err
	}
	if err := s.checkBackupWritable(); err != nil {
		return 0, fmt.Errorf("backup destination is not writable")
	}
	if err := s.runDocker(ctx, nil, io.Discard, "version", "--format", "{{.Server.Version}}"); err != nil {
		return 0, fmt.Errorf("docker is unavailable")
	}
	services, err := s.commandOutput(ctx, s.composeArgs("config", "--services")...)
	if err != nil || !containsLine(services, s.policy.ApplicationService) ||
		!containsLine(services, s.policy.DatabaseService) || !containsLine(services, s.policy.RedisService) {
		return 0, fmt.Errorf("compose deployment services are unavailable")
	}
	if requireApplicationHealth {
		if err := s.checkHTTP(ctx, "/health"); err != nil {
			return 0, fmt.Errorf("current application is not healthy enough to update")
		}
	}
	if err := s.checkDatabase(ctx); err != nil {
		return 0, fmt.Errorf("database is unavailable")
	}
	if err := s.checkRedis(ctx); err != nil {
		return 0, fmt.Errorf("redis is unavailable")
	}
	migration, err := s.currentMigration(ctx)
	if err != nil {
		return 0, err
	}
	if manifest != nil && (migration < manifest.MigrationMin || migration > manifest.MigrationMax) {
		return 0, fmt.Errorf("migration compatibility preflight failed")
	}
	return migration, nil
}

func (s *Service) preflightRollback(ctx context.Context) (int, error) {
	return s.preflight(ctx, nil, false)
}

// preflightRecovery intentionally does not query the application database:
// recovery must be retryable after an interrupted database recreation.
func (s *Service) preflightRecovery(ctx context.Context) error {
	if err := s.validateDeploymentFiles(ctx); err != nil {
		return safeDeploymentValidationError(err)
	}
	if err := s.checkSpaceAt(s.policy.DeploymentDirectory); err != nil {
		return err
	}
	if err := s.runDocker(ctx, nil, io.Discard, "version", "--format", "{{.Server.Version}}"); err != nil {
		return fmt.Errorf("docker is unavailable")
	}
	services, err := s.commandOutput(ctx, s.composeArgs("config", "--services")...)
	if err != nil || !containsLine(services, s.policy.ApplicationService) || !containsLine(services, s.policy.DatabaseService) || !containsLine(services, s.policy.RedisService) {
		return fmt.Errorf("compose deployment services are unavailable")
	}
	if err := s.checkPostgresMaintenance(ctx); err != nil {
		return err
	}
	return s.checkRedis(ctx)
}

func (s *Service) validateDeploymentFiles(ctx context.Context) error {
	for _, path := range s.policy.ComposeFiles {
		if _, err := readManagedFile(path, 2*1024*1024, false); err != nil {
			return validationComposeFile
		}
	}
	if _, err := validateManagedRegularFile(s.policy.EnvironmentFile, 2*1024*1024, true); err != nil {
		return validationEnvironmentFile
	}
	merged, err := s.commandOutput(ctx, s.composeArgs("config", "--no-interpolate", "--format", "json")...)
	if err != nil {
		return validationRawComposeCommand
	}
	var ownership composeDocument
	if err := json.Unmarshal([]byte(merged), &ownership); err != nil {
		return validationRawComposeJSON
	}
	applicationData, ok := ownership.Services[s.policy.ApplicationService]
	var image struct {
		Image string `json:"image"`
	}
	if !ok || json.Unmarshal(applicationData, &image) != nil {
		return validationRawComposeJSON
	}
	if !usesManagedImageVariable(image.Image) {
		return validationManagedImage
	}
	merged, err = s.commandOutput(ctx, s.composeArgs("config", "--format", "json")...)
	if err != nil {
		return validationRenderedComposeCommand
	}
	var compose composeDocument
	if err := json.Unmarshal([]byte(merged), &compose); err != nil {
		return validationRenderedComposeJSON
	}
	applicationData, ok = compose.Services[s.policy.ApplicationService]
	if !ok {
		return validationApplicationService
	}
	var application renderedComposeService
	if json.Unmarshal(applicationData, &application) != nil {
		return validationApplicationService
	}
	if _, ok := compose.Services[s.policy.DatabaseService]; !ok {
		return validationDatabaseService
	}
	if _, ok := compose.Services[s.policy.RedisService]; !ok {
		return validationRedisService
	}
	socketDirectory := filepath.Dir(s.policy.SocketPath)
	socketPath, hasSocketPath := composeEnvironmentValue(application.Environment, "SUB2API_UPDATER_SOCKET")
	updaterGID, hasUpdaterGID := composeEnvironmentValue(application.Environment, "SUB2API_UPDATER_GID")
	hasSocketMount := false
	if len(application.VolumesFrom) != 0 {
		return validationVolumesFrom
	}
	for _, volume := range application.Volumes {
		if volume.Type == "bind" && bindExposesDockerSocket(volume.Source) || filepath.Base(filepath.Clean(volume.Target)) == "docker.sock" {
			return validationDockerSocket
		}
		if volume.Type == "volume" {
			declaredData, exists := compose.Volumes[volume.Source]
			var declared renderedComposeVolume
			if !exists || json.Unmarshal(declaredData, &declared) != nil || declared.Name == "" {
				return validationNamedVolume
			}
			if bindExposesDockerSocket(declared.DriverOpts["device"]) {
				return validationDockerSocket
			}
			output, err := s.commandOutput(ctx, "volume", "inspect", "--format", "{{json .}}", declared.Name)
			var inspected inspectedDockerVolume
			if err != nil || json.Unmarshal([]byte(output), &inspected) != nil || inspected.Driver != "local" {
				return validationNamedVolume
			}
			if bindExposesDockerSocket(inspected.Options["device"]) {
				return validationDockerSocket
			}
			if len(declared.DriverOpts) != 0 || len(inspected.Options) != 0 {
				return validationNamedVolume
			}
		}
		if volume.Type == "bind" && volume.Source == socketDirectory && volume.Target == socketDirectory {
			hasSocketMount = true
		}
	}
	if !hasSocketPath || socketPath != s.policy.SocketPath || !hasUpdaterGID || !containsString(application.GroupAdd, updaterGID) || !hasSocketMount {
		return validationUpdaterSocketAccess
	}
	return nil
}

func safeDeploymentValidationError(err error) error {
	reason, ok := err.(deploymentValidationError)
	if !ok {
		reason = validationInternal
	}
	return fmt.Errorf("deployment structure check failed: %s", reason)
}

func usesManagedImageVariable(image string) bool {
	if image == "${SUB2API_IMAGE}" {
		return true
	}
	const prefix = "${SUB2API_IMAGE:-"
	if !strings.HasPrefix(image, prefix) || !strings.HasSuffix(image, "}") {
		return false
	}
	fallback := image[len(prefix) : len(image)-1]
	return fallback != "" && !strings.ContainsAny(fallback, "${}")
}

func bindExposesDockerSocket(source string) bool {
	paths := []string{source}
	if resolved, err := filepath.EvalSymlinks(source); err == nil {
		paths = append(paths, resolved)
	}
	for _, path := range paths {
		path = filepath.Clean(path)
		if filepath.Base(path) == "docker.sock" || pathWithin(path, "/run/docker.sock") || pathWithin(path, "/var/run/docker.sock") {
			return true
		}
	}
	return false
}

func composeEnvironmentValue(data json.RawMessage, name string) (string, bool) {
	var list []string
	if err := json.Unmarshal(data, &list); err == nil {
		for _, entry := range list {
			key, value, found := strings.Cut(entry, "=")
			if found && key == name {
				return value, true
			}
		}
		return "", false
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(data, &values); err != nil {
		return "", false
	}
	data, ok := values[name]
	var value *string
	if !ok || json.Unmarshal(data, &value) != nil || value == nil {
		return "", false
	}
	return *value, true
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func diskFreeBytes(path string) (uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, err
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize), nil
}

func (s *Service) checkSpaceAt(path string) error {
	available, err := s.freeBytes(path)
	if err != nil {
		return fmt.Errorf("read free disk space")
	}
	if available < s.policy.MinimumFreeBytes {
		return fmt.Errorf("insufficient free disk space")
	}
	return nil
}

func (s *Service) checkBackupWritable() error {
	if err := ensureManagedDirectory(s.policy.BackupDirectory, 0700, true); err != nil {
		return err
	}
	file, err := os.CreateTemp(s.policy.BackupDirectory, ".preflight-*")
	if err != nil {
		return err
	}
	path := file.Name()
	if err := file.Chmod(0600); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return os.Remove(path)
}

func (s *Service) pullAndVerify(ctx context.Context, manifest *updatecontract.Manifest) error {
	if err := s.runDocker(ctx, nil, io.Discard, "pull", manifest.Image); err != nil {
		return fmt.Errorf("approved image pull failed")
	}
	digests, err := s.imageDigests(ctx, manifest.Image)
	if err != nil {
		return fmt.Errorf("approved image digest inspection failed")
	}
	want := imageRepository(manifest.Image) + "@" + manifest.ImageDigest
	for _, digest := range digests {
		if digest == want {
			return nil
		}
	}
	return fmt.Errorf("pulled image digest does not match the approved manifest")
}

func (s *Service) createBackup(
	ctx context.Context,
	updateID, sourceVersion, targetVersion string,
	sourceMigration int,
	sourceUpdateID string,
) (_ *backupMetadata, resultErr error) {
	if err := ensureManagedDirectory(s.policy.BackupDirectory, 0700, true); err != nil {
		return nil, err
	}
	directory := filepath.Join(s.policy.BackupDirectory, s.now().UTC().Format("20060102T150405Z")+"-"+updateID)
	if err := os.Mkdir(directory, 0700); err != nil {
		return nil, err
	}
	if err := validateManagedDirectory(directory, true); err != nil {
		return nil, err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(directory)
		}
	}()

	environmentCopy := filepath.Join(directory, "deployment.env")
	databaseBackup := filepath.Join(directory, "postgres.dump")
	if err := copyRegularFile(s.policy.EnvironmentFile, environmentCopy, 0600, true); err != nil {
		return nil, err
	}
	composeFiles, err := backupComposeFiles(s.policy.ComposeFiles, directory)
	if err != nil {
		return nil, err
	}
	sourceImage, err := deploymentImageFromEnvironment(s.policy.EnvironmentFile)
	if err != nil {
		return nil, err
	}
	digests, err := s.imageDigests(ctx, sourceImage)
	if err != nil || len(digests) == 0 {
		return nil, fmt.Errorf("current image digest is unavailable")
	}
	sourceDigest := selectImageDigest(sourceImage, digests)
	if sourceDigest == "" {
		return nil, fmt.Errorf("current image digest is unavailable")
	}

	dump, err := os.OpenFile(databaseBackup, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	if info, statErr := dump.Stat(); statErr != nil || validateManagedFileInfo(info, true) != nil {
		_ = dump.Close()
		return nil, fmt.Errorf("invalid database backup file")
	}
	dumpErr := s.runDocker(ctx, nil, dump, s.composeArgs(
		"exec", "-T", s.policy.DatabaseService, "pg_dump", "-U", s.policy.DatabaseUser,
		"-d", s.policy.DatabaseName, "--format=custom", "--no-owner", "--no-privileges",
	)...)
	syncErr := dump.Sync()
	closeErr := dump.Close()
	if dumpErr != nil || syncErr != nil || closeErr != nil {
		return nil, fmt.Errorf("postgresql backup failed")
	}
	databaseSHA256, err := managedFileChecksum(databaseBackup)
	if err != nil {
		return nil, fmt.Errorf("postgresql backup checksum failed")
	}
	environmentSHA256, err := managedFileChecksum(environmentCopy)
	if err != nil {
		return nil, fmt.Errorf("deployment environment checksum failed")
	}

	metadata := &backupMetadata{
		UpdateID: updateID, Directory: directory, DatabaseBackup: databaseBackup,
		SourceUpdateID:  sourceUpdateID,
		EnvironmentCopy: environmentCopy, ComposeFiles: composeFiles,
		SourceVersion: sourceVersion, TargetVersion: targetVersion,
		SourceImage: sourceImage, SourceDigest: sourceDigest, SourceMigration: sourceMigration,
		DatabaseSHA256: databaseSHA256, EnvironmentSHA256: environmentSHA256,
		CreatedAt: s.now().UTC(),
	}
	data, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil || atomicWriteFile(filepath.Join(directory, "metadata.json"), append(data, '\n'), 0600) != nil {
		return nil, fmt.Errorf("backup metadata failed")
	}
	if err := s.validateBackupMetadata(metadata); err != nil {
		return nil, err
	}
	complete = true
	if err := syncDirectory(s.policy.BackupDirectory); err != nil {
		return nil, err
	}
	return metadata, nil
}

func (s *Service) runMigrations(ctx context.Context) error {
	return s.runDocker(ctx, nil, io.Discard, s.composeArgs(
		"run", "--rm", "--no-deps", s.policy.ApplicationService, "/app/sub2api", "--migrate",
	)...)
}

func (s *Service) stopApplication(ctx context.Context) error {
	return s.quiesceApplication(ctx)
}

// Inventory by Compose labels includes migration one-offs as well as service
// containers. Disable daemon restart before stopping, including across reboot.
func (s *Service) quiesceApplication(ctx context.Context) error {
	ids, err := s.applicationContainers(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.runDocker(ctx, nil, io.Discard, "update", "--restart=no", id); err != nil {
			return fmt.Errorf("disable application restart failed")
		}
		if err := s.runDocker(ctx, nil, io.Discard, "stop", id); err != nil {
			return fmt.Errorf("stop application failed")
		}
	}
	_, err = s.applicationFence(ctx)
	return err
}

func (s *Service) applicationContainers(ctx context.Context) ([]string, error) {
	config, err := s.commandOutput(ctx, s.composeArgs("config", "--format", "json")...)
	var compose composeDocument
	if err != nil || json.Unmarshal([]byte(config), &compose) != nil || compose.Name == "" {
		return nil, fmt.Errorf("application container inventory unavailable")
	}
	output, err := s.commandOutput(ctx, "ps", "-a", "-q", "--no-trunc",
		"--filter", "label=com.docker.compose.project="+compose.Name,
		"--filter", "label=com.docker.compose.service="+s.policy.ApplicationService)
	if err != nil {
		return nil, fmt.Errorf("application container inventory unavailable")
	}
	ids := strings.Fields(output)
	sort.Strings(ids)
	for _, id := range ids {
		if !containerIDPattern.MatchString(id) {
			return nil, fmt.Errorf("invalid application container identity")
		}
	}
	return ids, nil
}

func (s *Service) applicationFence(ctx context.Context) ([]quiescedContainer, error) {
	ids, err := s.applicationContainers(ctx)
	if err != nil {
		return nil, err
	}
	fence := make([]quiescedContainer, 0, len(ids))
	for _, id := range ids {
		status, err := s.commandOutput(ctx, "inspect", "--format", `{"State":{{json .State}},"HostConfig":{"RestartPolicy":{{json .HostConfig.RestartPolicy}}}}`, id)
		var container struct {
			State struct {
				Running, Restarting, Paused bool
				Status, StartedAt           string
			}
			HostConfig struct{ RestartPolicy struct{ Name string } }
		}
		if err != nil || json.Unmarshal([]byte(status), &container) != nil || container.State.Running || container.State.Restarting || container.State.Paused ||
			(container.State.Status != "exited" && container.State.Status != "created" && container.State.Status != "dead") ||
			container.State.StartedAt == "" || container.HostConfig.RestartPolicy.Name != "no" {
			return nil, fmt.Errorf("application quiescence could not be verified")
		}
		fence = append(fence, quiescedContainer{ID: id, StartedAt: container.State.StartedAt})
	}
	return fence, nil
}

var containerIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s *Service) startApplication(ctx context.Context) error {
	return s.runDocker(ctx, nil, io.Discard, s.composeArgs("up", "-d", "--no-deps", s.policy.ApplicationService)...)
}

func (s *Service) validateDeployment(ctx context.Context, expectedMigration int) error {
	deadline := time.Now().Add(s.policy.healthTimeout())
	var lastErr error
	for {
		lastErr = s.validateDeploymentOnce(ctx, expectedMigration)
		if lastErr == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("post-update health validation failed")
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("post-update health validation canceled")
		case <-time.After(time.Second):
		}
	}
}

func (s *Service) validateDeploymentOnce(ctx context.Context, expectedMigration int) error {
	for _, path := range []string{"/health", "/", "/api/v1/settings/public"} {
		if err := s.checkHTTP(ctx, path); err != nil {
			return err
		}
	}
	if err := s.checkDatabase(ctx); err != nil {
		return err
	}
	if err := s.checkRedis(ctx); err != nil {
		return err
	}
	migration, err := s.currentMigration(ctx)
	if err != nil || migration != expectedMigration {
		return fmt.Errorf("migration target validation failed")
	}
	return nil
}

func (s *Service) restoreImmediate(ctx context.Context, backup *backupMetadata, forceDatabaseRestore bool, state *persistedState) error {
	if state == nil || backup == nil || state.Backup == nil || state.Backup.UpdateID != backup.UpdateID {
		return fmt.Errorf("restore requires recorded update state")
	}
	if state.Exposure != preExposure || state.Recovery != nil {
		if state.Recovery == nil || state.Recovery.SourceUpdateID != backup.UpdateID ||
			state.Recovery.Phase == recoveryPreparing || state.Recovery.Phase == recoveryCompleted || state.Recovery.Phase == recoverySourceStarting {
			return fmt.Errorf("restore requires a verified rescue backup")
		}
		if err := s.validateRecoveryBackup(state.Recovery.Rescue); err != nil {
			return fmt.Errorf("rescue validation failed")
		}
		if err := s.validateArchive(ctx, state.Recovery.Rescue); err != nil {
			return err
		}
		if state.Status.LastAttempt == nil || state.Status.LastAttempt.Action != updatecontract.OperationRecover ||
			state.Status.LastAttempt.OperationID != state.Recovery.AuthorizationID {
			return fmt.Errorf("restore requires operation-bound authorization")
		}
		fence, err := s.applicationFence(ctx)
		if err != nil || !reflect.DeepEqual(fence, state.Recovery.Quiesced) {
			return fmt.Errorf("application changed since rescue; prepare recovery again")
		}
	}
	if err := s.validateBackupMetadata(backup); err != nil {
		return fmt.Errorf("rollback backup validation failed")
	}
	if err := s.stopApplication(ctx); err != nil {
		return fmt.Errorf("stop application before restore failed")
	}
	restoreDatabase := forceDatabaseRestore
	if !restoreDatabase {
		currentMigration, err := s.currentMigration(ctx)
		if err != nil {
			return err
		}
		if currentMigration > backup.SourceMigration {
			restoreDatabase = true
		} else if currentMigration < backup.SourceMigration {
			return fmt.Errorf("database migration state moved backwards unexpectedly")
		}
	}
	if restoreDatabase {
		if err := s.validateRecoveryBackup(backup); err != nil {
			return fmt.Errorf("rollback backup checksum validation failed")
		}
		if err := s.validateArchive(ctx, backup); err != nil {
			return err
		}
		if state.Recovery != nil {
			state.Recovery.Phase = recoveryRestoring
			if err := s.store.save(*state); err != nil {
				return fmt.Errorf("recovery state persistence failed")
			}
		}
		dump, err := openManagedFile(backup.DatabaseBackup, 0, true)
		if err != nil {
			return err
		}
		if err := s.recreateDatabase(ctx); err != nil {
			_ = dump.Close()
			return err
		}
		restoreErr := s.runDocker(ctx, dump, io.Discard, s.composeArgs(
			"exec", "-T", s.policy.DatabaseService, "pg_restore", "-U", s.policy.DatabaseUser,
			"-d", s.policy.DatabaseName, "--no-owner", "--no-privileges",
			"--exit-on-error",
		)...)
		_ = dump.Close()
		if restoreErr != nil {
			return fmt.Errorf("database restore failed")
		}
		if state.Recovery != nil {
			state.Recovery.Phase = recoveryDatabaseRestored
			if err := s.store.save(*state); err != nil {
				return fmt.Errorf("recovery state persistence failed")
			}
			if err := s.auditEvent(state, "original_backup_restored"); err != nil {
				return fmt.Errorf("recovery audit failed")
			}
		}
	}
	if state.Recovery != nil {
		state.Recovery.Phase = recoverySourceStarting
		if err := s.store.save(*state); err != nil {
			return fmt.Errorf("recovery state persistence failed")
		}
	}
	if err := s.restoreApplication(ctx, backup); err != nil {
		return err
	}
	if state.Recovery != nil {
		if err := s.auditEvent(state, "source_image_restored"); err != nil {
			return fmt.Errorf("recovery audit failed")
		}
	}
	return s.validateDeployment(ctx, backup.SourceMigration)
}

func (s *Service) pullAndVerifyRecordedImage(ctx context.Context, digest string) error {
	if err := s.runDocker(ctx, nil, io.Discard, "pull", digest); err != nil {
		return fmt.Errorf("previous image pull failed")
	}
	digests, err := s.imageDigests(ctx, digest)
	if err != nil || !containsString(digests, digest) {
		return fmt.Errorf("previous image digest is unavailable")
	}
	return nil
}

func (s *Service) validateRunningApplicationImage(ctx context.Context, expected string) error {
	containerID, err := s.commandOutput(ctx, s.composeArgs("ps", "-q", s.policy.ApplicationService)...)
	if err != nil || strings.TrimSpace(containerID) == "" {
		return fmt.Errorf("recovered application container is unavailable")
	}
	image, err := s.commandOutput(ctx, "inspect", "--format", "{{.Config.Image}}", strings.TrimSpace(containerID))
	if err != nil || strings.TrimSpace(image) != expected {
		return fmt.Errorf("recovered application image does not match the recorded digest")
	}
	return nil
}

func (s *Service) recreateDatabase(ctx context.Context) error {
	maintenanceDatabase := s.maintenanceDatabase()
	database := `"` + s.policy.DatabaseName + `"`
	owner := `"` + s.policy.DatabaseUser + `"`
	if err := s.runDocker(ctx, nil, io.Discard, s.composeArgs(
		"exec", "-T", s.policy.DatabaseService, "psql", "-U", s.policy.DatabaseUser,
		"-d", maintenanceDatabase, "-v", "ON_ERROR_STOP=1",
		"-c", "DROP DATABASE IF EXISTS "+database+" WITH (FORCE)",
		"-c", "CREATE DATABASE "+database+" OWNER "+owner,
	)...); err != nil {
		return fmt.Errorf("database recreation failed")
	}
	return nil
}

func (s *Service) maintenanceDatabase() string {
	if s.policy.DatabaseName == "postgres" {
		return "template1"
	}
	return "postgres"
}

func (s *Service) restoreApplication(ctx context.Context, backup *backupMetadata) error {
	migration, err := s.currentMigration(ctx)
	if err != nil || migration != backup.SourceMigration {
		return fmt.Errorf("source image startup blocked because database schema differs")
	}
	if backup.SourceVersion == "0.2.3-rework.6" && migration > 244 {
		return fmt.Errorf("source image startup blocked: .6 is incompatible with schema249")
	}
	if err := s.runDocker(ctx, nil, io.Discard, "pull", backup.SourceDigest); err != nil {
		return fmt.Errorf("previous image pull failed")
	}
	if err := copyRegularFile(backup.EnvironmentCopy, s.policy.EnvironmentFile, 0600, true); err != nil {
		return fmt.Errorf("restore deployment environment failed")
	}
	if err := rewriteEnvironmentImage(s.policy.EnvironmentFile, backup.SourceDigest); err != nil {
		return fmt.Errorf("pin previous image failed")
	}
	return s.runDocker(ctx, nil, io.Discard, s.composeArgs("up", "-d", "--no-deps", "--force-recreate", s.policy.ApplicationService)...)
}

func (s *Service) checkHTTP(ctx context.Context, path string) error {
	endpoint := strings.TrimSuffix(s.policy.HealthBaseURL, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := s.healthHTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("health endpoint returned status %d", resp.StatusCode)
	}
	return nil
}

func (s *Service) checkDatabase(ctx context.Context) error {
	return s.runDocker(ctx, nil, io.Discard, s.composeArgs(
		"exec", "-T", s.policy.DatabaseService, "pg_isready", "-U", s.policy.DatabaseUser, "-d", s.policy.DatabaseName,
	)...)
}

func (s *Service) checkPostgresMaintenance(ctx context.Context) error {
	maintenanceDatabase := s.maintenanceDatabase()
	output, err := s.commandOutput(ctx, s.composeArgs(
		"exec", "-T", s.policy.DatabaseService, "psql", "-U", s.policy.DatabaseUser, "-d", maintenanceDatabase,
		"-v", "ON_ERROR_STOP=1", "-Atc", "SELECT rolsuper OR rolcreatedb FROM pg_roles WHERE rolname = current_user",
	)...)
	if err != nil || strings.TrimSpace(output) != "t" {
		return fmt.Errorf("database recovery permissions are unavailable")
	}
	return nil
}

func (s *Service) checkRedis(ctx context.Context) error {
	output, err := s.commandOutput(ctx, s.composeArgs(
		"exec", "-T", s.policy.RedisService, "env", "-u", "REDISCLI_AUTH", "redis-cli", "--raw", "ping",
	)...)
	response := strings.TrimSpace(output)
	if err == nil && response == "PONG" {
		return nil
	}
	if err != nil || !strings.HasPrefix(response, "NOAUTH ") {
		return fmt.Errorf("redis ping failed")
	}
	output, err = s.commandOutput(ctx, s.composeArgs(
		"exec", "-T", s.policy.RedisService, "redis-cli", "--raw", "ping",
	)...)
	if err == nil && strings.TrimSpace(output) == "PONG" {
		return nil
	}
	return fmt.Errorf("redis ping failed")
}

func (s *Service) currentMigration(ctx context.Context) (int, error) {
	output, err := s.commandOutput(ctx, s.composeArgs(
		"exec", "-T", s.policy.DatabaseService, "psql", "-U", s.policy.DatabaseUser,
		"-d", s.policy.DatabaseName, "-Atc", migrationQuery,
	)...)
	if err != nil {
		return 0, fmt.Errorf("read migration state failed")
	}
	return parseMigrationOutput(output)
}

func (s *Service) imageDigests(ctx context.Context, image string) ([]string, error) {
	output, err := s.commandOutput(ctx, "image", "inspect", "--format", "{{json .RepoDigests}}", image)
	if err != nil {
		return nil, err
	}
	var digests []string
	if err := json.Unmarshal([]byte(strings.TrimSpace(output)), &digests); err != nil {
		return nil, fmt.Errorf("invalid Docker digest output")
	}
	return digests, nil
}

func (s *Service) composeArgs(args ...string) []string {
	prefix := []string{"compose", "--project-directory", s.policy.DeploymentDirectory}
	for _, path := range s.policy.ComposeFiles {
		prefix = append(prefix, "-f", path)
	}
	prefix = append(prefix, "--env-file", s.policy.EnvironmentFile)
	return append(prefix, args...)
}

func (s *Service) runDocker(ctx context.Context, stdin io.Reader, stdout io.Writer, args ...string) error {
	return s.runner.Run(ctx, stdin, stdout, s.policy.DockerBinary, args...)
}

func (s *Service) commandOutput(ctx context.Context, args ...string) (string, error) {
	var output boundedBuffer
	if err := s.runDocker(ctx, nil, &output, args...); err != nil {
		return "", err
	}
	return output.String(), nil
}

func containsLine(output, wanted string) bool {
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) == wanted {
			return true
		}
	}
	return false
}

func deploymentImageFromEnvironment(path string) (string, error) {
	data, err := readManagedFile(path, 2*1024*1024, true)
	if err != nil {
		return "", err
	}
	image := ""
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "SUB2API_IMAGE=") {
			if image != "" {
				return "", fmt.Errorf("duplicate SUB2API_IMAGE entries")
			}
			image = strings.TrimSpace(strings.TrimPrefix(line, "SUB2API_IMAGE="))
		}
	}
	if image == "" {
		image = defaultDeploymentImage
	}
	if strings.ContainsAny(image, "\r\n\x00") {
		return "", fmt.Errorf("invalid SUB2API_IMAGE value")
	}
	return image, nil
}

func rewriteEnvironmentImage(path, image string) error {
	if strings.TrimSpace(image) != image || strings.ContainsAny(image, "\r\n\x00") {
		return fmt.Errorf("invalid image value")
	}
	info, err := validateManagedRegularFile(path, 2*1024*1024, true)
	if err != nil {
		return fmt.Errorf("invalid environment file")
	}
	data, err := readManagedFile(path, 2*1024*1024, true)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	found := false
	for index, line := range lines {
		if strings.HasPrefix(line, "SUB2API_IMAGE=") {
			if found {
				return fmt.Errorf("duplicate SUB2API_IMAGE entries")
			}
			lines[index] = "SUB2API_IMAGE=" + image
			found = true
		}
	}
	if !found {
		if len(lines) > 0 && lines[len(lines)-1] != "" {
			lines = append(lines, "")
		}
		lines = append(lines, "SUB2API_IMAGE="+image, "")
	}
	return atomicWriteFile(path, []byte(strings.Join(lines, "\n")), info.Mode().Perm())
}

func copyRegularFile(source, destination string, mode os.FileMode, sourcePrivate bool) error {
	data, err := readManagedFile(source, 16*1024*1024, sourcePrivate)
	if err != nil {
		return fmt.Errorf("invalid backup source")
	}
	return atomicWriteFile(destination, data, mode)
}

func backupComposeFiles(paths []string, directory string) ([]backupComposeFile, error) {
	files := make([]backupComposeFile, 0, len(paths))
	for index, originalPath := range paths {
		data, err := readManagedFile(originalPath, 2*1024*1024, false)
		if err != nil {
			return nil, fmt.Errorf("invalid backup source")
		}
		backupPath := filepath.Join(directory, fmt.Sprintf("compose-%03d.yaml", index))
		if err := atomicWriteFile(backupPath, data, 0600); err != nil {
			return nil, err
		}
		files = append(files, backupComposeFile{
			OriginalPath: originalPath,
			BackupPath:   backupPath,
			SHA256:       composeChecksum(data),
		})
	}
	return files, nil
}

func composeChecksum(data []byte) string {
	digest := sha256.Sum256(data)
	return fmt.Sprintf("sha256:%x", digest)
}

func managedFileChecksum(path string) (string, error) {
	file, err := openManagedFile(path, 0, true)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", hash.Sum(nil)), nil
}

func (s *Service) validateBackupMetadata(backup *backupMetadata) error {
	if backup == nil || backup.Directory == s.policy.BackupDirectory || !pathWithin(s.policy.BackupDirectory, backup.Directory) {
		return fmt.Errorf("invalid backup directory")
	}
	if err := validateManagedDirectory(backup.Directory, true); err != nil {
		return err
	}
	if backup.DatabaseBackup != filepath.Join(backup.Directory, "postgres.dump") || backup.EnvironmentCopy != filepath.Join(backup.Directory, "deployment.env") {
		return fmt.Errorf("invalid backup path")
	}
	for _, path := range []string{backup.DatabaseBackup, backup.EnvironmentCopy} {
		if _, err := validateManagedRegularFile(path, 0, true); err != nil {
			return err
		}
	}
	if _, err := validateManagedRegularFile(filepath.Join(backup.Directory, "metadata.json"), maxStateBytes, true); err != nil {
		return err
	}
	if len(backup.ComposeFiles) != len(s.policy.ComposeFiles) {
		return fmt.Errorf("invalid backup compose file set")
	}
	for index, file := range backup.ComposeFiles {
		if file.OriginalPath != s.policy.ComposeFiles[index] ||
			file.BackupPath != filepath.Join(backup.Directory, fmt.Sprintf("compose-%03d.yaml", index)) {
			return fmt.Errorf("invalid backup compose file identity")
		}
		data, err := readManagedFile(file.BackupPath, 2*1024*1024, true)
		if err != nil || file.SHA256 != composeChecksum(data) {
			return fmt.Errorf("invalid backup compose file checksum")
		}
	}
	data, err := readManagedFile(filepath.Join(backup.Directory, "metadata.json"), maxStateBytes, true)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	var recorded backupMetadata
	if err := decoder.Decode(&recorded); err != nil || !reflect.DeepEqual(recorded, *backup) {
		return fmt.Errorf("backup metadata does not match recorded state")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("invalid backup metadata")
	}
	return nil
}

func (s *Service) validateRecoveryBackup(backup *backupMetadata) error {
	if err := s.validateBackupMetadata(backup); err != nil {
		return err
	}
	databaseSHA256, databaseErr := managedFileChecksum(backup.DatabaseBackup)
	environmentSHA256, environmentErr := managedFileChecksum(backup.EnvironmentCopy)
	if databaseErr != nil || environmentErr != nil || backup.DatabaseSHA256 == "" || backup.EnvironmentSHA256 == "" ||
		backup.DatabaseSHA256 != databaseSHA256 || backup.EnvironmentSHA256 != environmentSHA256 {
		return fmt.Errorf("invalid recovery backup checksum")
	}
	recordedEnvironment, err := recoveryEnvironmentWithoutImage(backup.EnvironmentCopy)
	if err != nil {
		return fmt.Errorf("invalid recovery backup environment")
	}
	liveEnvironment, err := recoveryEnvironmentWithoutImage(s.policy.EnvironmentFile)
	if err != nil || liveEnvironment != recordedEnvironment {
		return fmt.Errorf("live deployment environment does not match recovery backup")
	}
	for index, file := range backup.ComposeFiles {
		data, err := readManagedFile(s.policy.ComposeFiles[index], 2*1024*1024, false)
		if err != nil || composeChecksum(data) != file.SHA256 {
			return fmt.Errorf("live compose files do not match recovery backup")
		}
	}
	return nil
}

func recoveryEnvironmentWithoutImage(path string) (string, error) {
	data, err := readManagedFile(path, 2*1024*1024, true)
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	filtered := make([]string, 0, len(lines))
	images := 0
	for _, line := range lines {
		if strings.HasPrefix(line, "SUB2API_IMAGE=") {
			images++
			continue
		}
		filtered = append(filtered, line)
	}
	if images > 1 {
		return "", fmt.Errorf("duplicate SUB2API_IMAGE entries")
	}
	for len(filtered) > 0 && filtered[len(filtered)-1] == "" {
		filtered = filtered[:len(filtered)-1]
	}
	return strings.Join(filtered, "\n"), nil
}

func selectImageDigest(image string, digests []string) string {
	repository := imageRepository(image)
	for _, digest := range digests {
		if strings.HasPrefix(digest, repository+"@sha256:") {
			return digest
		}
	}
	return ""
}

func imageRepository(image string) string {
	image = strings.SplitN(image, "@", 2)[0]
	lastSlash := strings.LastIndex(image, "/")
	if colon := strings.LastIndex(image, ":"); colon > lastSlash {
		image = image[:colon]
	}
	return image
}

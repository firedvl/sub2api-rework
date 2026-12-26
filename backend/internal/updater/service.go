package updater

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/updatecontract"
	"golang.org/x/mod/semver"
)

const Version = "1.1.6"

var actorPattern = regexp.MustCompile(`^admin:[1-9][0-9]*$`)
var operationIDPattern = regexp.MustCompile(`^upd-[0-9a-f]{24}$`)

type Service struct {
	policy     Policy
	runner     CommandRunner
	fetcher    ManifestFetcher
	store      *stateStore
	healthHTTP *http.Client
	freeBytes  func(string) (uint64, error)
	now        func() time.Time
	statusMu   sync.RWMutex
	statusErr  *updatecontract.UpdaterStatus
}

func NewService(policy Policy, runner CommandRunner, fetcher ManifestFetcher) (*Service, error) {
	if err := policy.Validate(); err != nil {
		return nil, err
	}
	if err := validateManagedPaths(policy); err != nil {
		return nil, fmt.Errorf("validate updater paths: %w", err)
	}
	lock, err := tryOperationLock(policy.LockPath)
	if err != nil {
		return nil, err
	}
	defer lock.release()
	if runner == nil {
		runner = ExecRunner{Directory: policy.DeploymentDirectory}
	}
	if fetcher == nil {
		fetcher = NewHTTPManifestFetcher(policy.ManifestBaseURL)
	}
	service := &Service{
		policy: policy, runner: runner, fetcher: fetcher, store: newStateStore(policy), now: time.Now, freeBytes: diskFreeBytes,
		healthHTTP: &http.Client{
			Timeout:       5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	state, err := service.store.load(policy.InitialInstalledVersion, policy.InitialMigration, Version)
	if err != nil {
		return nil, fmt.Errorf("load updater state: %w", err)
	}
	if state.Status.Busy {
		state.Status.Busy = false
		switch state.Status.State {
		case updatecontract.UpdaterStateInstalling, updatecontract.UpdaterStateRollingBack, updatecontract.UpdaterStateCritical:
			state.Status.State = updatecontract.UpdaterStateCritical
		default:
			state.Status.State = updatecontract.UpdaterStateFailed
		}
		state.Status.LastError = "The previous updater operation was interrupted. Review the deployment before retrying."
	}
	if state.Status.State == updatecontract.UpdaterStateCritical {
		ctx, cancel := context.WithTimeout(context.Background(), policy.operationTimeout())
		err := service.quiesceApplication(ctx)
		cancel()
		if err != nil {
			state.Status.LastError = "Recovery required; application quiescence could not be verified."
		}
	}
	state.Status.UpdaterVersion = Version
	if state.Backup != nil {
		if err := service.validateBackupMetadata(state.Backup); err != nil {
			return nil, fmt.Errorf("validate updater backup: %w", err)
		}
	}
	state.Status.Healthy = true
	if err := service.store.save(state); err != nil {
		return nil, fmt.Errorf("initialize updater state: %w", err)
	}
	return service, nil
}

func (s *Service) Status() (updatecontract.UpdaterStatus, error) {
	s.statusMu.RLock()
	if s.statusErr != nil {
		status := *s.statusErr
		s.statusMu.RUnlock()
		return status, nil
	}
	s.statusMu.RUnlock()
	state, err := s.store.load(s.policy.InitialInstalledVersion, s.policy.InitialMigration, Version)
	if err != nil {
		return updatecontract.UpdaterStatus{}, err
	}
	state.Status.Healthy = true
	return state.Status, nil
}

func (s *Service) Start(action updatecontract.Operation, request updatecontract.OperationRequest) (*updatecontract.OperationAccepted, error) {
	if err := validateOperationRequest(action, request); err != nil {
		return nil, err
	}
	lock, err := tryOperationLock(s.policy.LockPath)
	if err != nil {
		return nil, err
	}
	state, err := s.store.load(s.policy.InitialInstalledVersion, s.policy.InitialMigration, Version)
	if err != nil {
		lock.release()
		return nil, err
	}
	if state.Status.Busy {
		lock.release()
		return nil, ErrOperationBusy
	}
	if state.Status.State == updatecontract.UpdaterStateCritical &&
		action != updatecontract.OperationRecover && action != updatecontract.OperationPrepareRecovery {
		lock.release()
		return nil, fmt.Errorf("updater requires recovery before another prepare or install")
	}
	if action == updatecontract.OperationRollback || action == updatecontract.OperationRecover || action == updatecontract.OperationPrepareRecovery {
		if state.Backup == nil || state.Backup.SourceVersion != request.Version || state.Status.RollbackVersion != request.Version {
			lock.release()
			return nil, fmt.Errorf("requested version is not the recorded rollback target")
		}
		if err := s.validateBackupMetadata(state.Backup); err != nil {
			lock.release()
			if action == updatecontract.OperationRecover {
				return nil, fmt.Errorf("recorded recovery backup is invalid")
			}
			return nil, fmt.Errorf("recorded rollback backup is invalid")
		}
		if action == updatecontract.OperationRecover || action == updatecontract.OperationPrepareRecovery {
			if err := s.validateRecoveryBackup(state.Backup); err != nil {
				lock.release()
				return nil, fmt.Errorf("recorded recovery backup is invalid")
			}
		}
		if action == updatecontract.OperationRecover {
			if state.Recovery == nil || state.Recovery.Phase == recoveryPreparing || state.Recovery.Phase == recoveryCompleted || state.Recovery.Phase == recoverySourceStarting ||
				request.Confirmation != recoveryConfirmation(state) {
				lock.release()
				return nil, fmt.Errorf("prepared rescue and operation-bound recovery confirmation required")
			}
			if err := s.validateRecoveryBackup(state.Recovery.Rescue); err != nil {
				lock.release()
				return nil, fmt.Errorf("recorded rescue backup is invalid")
			}
		}
	} else if updatecontract.CompareRework(request.Version, state.Status.InstalledVersion) <= 0 {
		lock.release()
		return nil, fmt.Errorf("target version must be newer than the installed version")
	}

	// Accepting an install clears the rollback target. Accepting a rescue
	// puts the application into critical state even on a preflight failure.
	if action == updatecontract.OperationInstall || (action == updatecontract.OperationPrepareRecovery && !reuseRescue(state.Recovery)) {
		if err := s.checkSpaceAt(s.policy.BackupDirectory); err != nil {
			lock.release()
			return nil, fmt.Errorf("backup destination: %w", err)
		}
	}

	operationID, err := newOperationID()
	if err != nil {
		lock.release()
		return nil, err
	}
	now := s.now().UTC()
	summary := updatecontract.OperationSummary{
		OperationID: operationID, Action: action, Actor: request.Actor,
		SourceVersion: state.Status.InstalledVersion, TargetVersion: request.Version,
		StartedAt: now, Result: "running",
	}
	state.Status.Busy = true
	state.Status.LastError = ""
	state.Status.LastAttempt = &summary
	if action == updatecontract.OperationRecover || action == updatecontract.OperationPrepareRecovery {
		// An accepted database restore must survive interruption as critical.
		state.Status.State = updatecontract.UpdaterStateCritical
	} else if state.Status.State != updatecontract.UpdaterStateCritical {
		state.Status.State = operationState(action)
	}
	if action == updatecontract.OperationRecover {
		// Consume consent durably before commands; retries require fresh consent.
		state.Recovery.AuthorizationID = operationID
	}
	if action == updatecontract.OperationPrepareRecovery && state.Recovery != nil {
		state.Recovery.AuthorizationID = operationID
		if !reuseRescue(state.Recovery) {
			state.Recovery.Phase = recoveryPreparing
		}
	}
	if action == updatecontract.OperationInstall {
		// An interrupted new install must never authorize an older snapshot.
		state.Backup, state.Recovery, state.Exposure = nil, nil, ""
		state.Status.RollbackVersion = ""
	}
	if err := s.store.save(state); err != nil {
		lock.release()
		return nil, err
	}

	go s.runOperation(action, request, summary, state, lock)
	return &updatecontract.OperationAccepted{OperationID: operationID, Action: action, State: "accepted"}, nil
}

func validateOperationRequest(action updatecontract.Operation, request updatecontract.OperationRequest) error {
	if !updatecontract.IsReworkVersion(request.Version) || !actorPattern.MatchString(request.Actor) || len(request.Actor) > 64 {
		return fmt.Errorf("invalid updater request")
	}
	switch action {
	case updatecontract.OperationPrepare:
		if request.Confirmation != "" {
			return fmt.Errorf("prepare does not accept confirmation data")
		}
	case updatecontract.OperationInstall:
		if request.Confirmation != "INSTALL "+request.Version {
			return fmt.Errorf("install confirmation mismatch")
		}
	case updatecontract.OperationRollback:
		if request.Confirmation != "ROLLBACK "+request.Version {
			return fmt.Errorf("rollback confirmation mismatch")
		}
	case updatecontract.OperationRecover:
		if !strings.HasPrefix(request.Confirmation, "RESTORE PREUPDATE DATABASE "+request.Version+" USING RESCUE ") || len(request.Confirmation) > 512 {
			return fmt.Errorf("recovery confirmation mismatch")
		}
	case updatecontract.OperationPrepareRecovery:
		if request.Confirmation != "PREPARE RECOVERY "+request.Version {
			return fmt.Errorf("recovery preparation confirmation mismatch")
		}
	default:
		return fmt.Errorf("unsupported updater operation")
	}
	return nil
}

func operationState(action updatecontract.Operation) updatecontract.UpdaterState {
	switch action {
	case updatecontract.OperationPrepare:
		return updatecontract.UpdaterStatePreparing
	case updatecontract.OperationInstall:
		return updatecontract.UpdaterStateInstalling
	case updatecontract.OperationRollback:
		return updatecontract.UpdaterStateRollingBack
	case updatecontract.OperationRecover:
		return updatecontract.UpdaterStateRollingBack
	case updatecontract.OperationPrepareRecovery:
		return updatecontract.UpdaterStateCritical
	default:
		return updatecontract.UpdaterStateFailed
	}
}

func (s *Service) runOperation(
	action updatecontract.Operation,
	request updatecontract.OperationRequest,
	summary updatecontract.OperationSummary,
	state persistedState,
	lock *operationLock,
) {
	ctx, cancel := context.WithTimeout(context.Background(), s.policy.operationTimeout())
	defer cancel()

	var operationErr error
	switch action {
	case updatecontract.OperationPrepare:
		operationErr = s.prepare(ctx, request.Version, &state)
	case updatecontract.OperationInstall:
		operationErr = s.install(ctx, request.Version, &summary, &state)
	case updatecontract.OperationRollback:
		operationErr = s.rollback(ctx, request.Version, &state)
	case updatecontract.OperationRecover:
		operationErr = s.recover(ctx, request.Version, &state)
	case updatecontract.OperationPrepareRecovery:
		operationErr = s.prepareRecovery(ctx, &summary, &state)
	}
	s.finish(summary, operationErr, &state)
	lock.release()
}

func (s *Service) prepare(ctx context.Context, version string, state *persistedState) error {
	manifest, err := s.approvedManifest(ctx, version, state.Status.CurrentMigration)
	if err != nil {
		return err
	}
	if _, err := s.preflight(ctx, manifest, true); err != nil {
		return err
	}
	if err := s.pullAndVerify(ctx, manifest); err != nil {
		return err
	}
	state.Prepared = manifest
	state.Status.PreparedVersion = manifest.ReworkVersion
	state.Status.State = updatecontract.UpdaterStatePrepared
	return nil
}

func (s *Service) install(ctx context.Context, version string, summary *updatecontract.OperationSummary, state *persistedState) error {
	manifest, err := s.approvedManifest(ctx, version, state.Status.CurrentMigration)
	if err != nil {
		return err
	}
	if state.Prepared == nil || state.Prepared.ReworkVersion != manifest.ReworkVersion ||
		state.Prepared.ImageDigest != manifest.ImageDigest || state.Prepared.GitSHA != manifest.GitSHA {
		return fmt.Errorf("release must be prepared again before installation")
	}
	currentMigration, err := s.preflight(ctx, manifest, true)
	if err != nil {
		return err
	}
	if err := s.pullAndVerify(ctx, manifest); err != nil {
		return err
	}
	// The image pull may have consumed space on the backup volume.
	if err := s.checkSpaceAt(s.policy.BackupDirectory); err != nil {
		return fmt.Errorf("backup destination: %w", err)
	}
	if err := s.quiesceApplication(ctx); err != nil {
		return s.resumeUnchangedSource(summary, state, currentMigration, "application quiescence failed")
	}
	backup, err := s.createBackup(ctx, summary.OperationID, state.Status.InstalledVersion, version, currentMigration, "")
	if err != nil {
		return s.resumeUnchangedSource(summary, state, currentMigration, "backup failed")
	}
	if err := s.validateRecoveryBackup(backup); err != nil {
		return s.resumeUnchangedSource(summary, state, currentMigration, "backup checksum validation failed")
	}
	if err := s.validateArchive(ctx, backup); err != nil {
		return s.resumeUnchangedSource(summary, state, currentMigration, "backup archive validation failed")
	}
	state.Backup = backup
	state.Exposure = preExposure
	state.Recovery = nil
	state.Status.RollbackVersion = backup.SourceVersion
	if err := s.store.save(*state); err != nil {
		return s.resumeUnchangedSource(summary, state, currentMigration, "backup state persistence failed")
	}
	if err := ctx.Err(); err != nil {
		return s.resumeUnchangedSource(summary, state, currentMigration, "installation canceled before activation")
	}

	migrationAttempted := false
	err = rewriteEnvironmentImage(s.policy.EnvironmentFile, manifest.ImmutableImage())
	if err != nil {
		err = fmt.Errorf("activate approved image failed")
	}
	if err == nil {
		migrationAttempted = true
		err = s.runMigrations(ctx)
	}
	if err == nil {
		state.Status.CurrentMigration, err = s.currentMigration(ctx)
		if err == nil && state.Status.CurrentMigration != manifest.MigrationMax {
			err = fmt.Errorf("migration target validation failed")
		}
	}
	if err == nil {
		state.Exposure = exposurePossible
		err = s.store.save(*state)
		if err != nil {
			err = fmt.Errorf("candidate exposure state persistence failed")
		}
		if err == nil {
			err = s.auditEvent(state, "candidate_exposure_possible")
			if err != nil {
				err = fmt.Errorf("candidate exposure audit persistence failed")
			}
		}
		if err == nil {
			err = s.startApplication(ctx)
		}
	}
	if err == nil {
		err = s.validateDeployment(ctx, manifest.MigrationMax)
	}
	if err != nil {
		recoveryCtx, cancelRecovery := context.WithTimeout(context.Background(), s.policy.operationTimeout())
		if state.Exposure != preExposure {
			state.Status.State = updatecontract.UpdaterStateCritical
			summary.RollbackResult = "suppressed"
			quiesceErr := s.quiesceApplication(recoveryCtx)
			cancelRecovery()
			_ = s.auditEvent(state, "automatic_restore_suppressed_after_exposure")
			if quiesceErr != nil {
				return fmt.Errorf("recovery required; application quiescence could not be verified")
			}
			return fmt.Errorf("recovery required; candidate exposure was possible; current database and pre-update backup preserved")
		}
		rollbackErr := s.restoreImmediate(recoveryCtx, backup, migrationAttempted, state)
		cancelRecovery()
		if rollbackErr != nil {
			summary.RollbackResult = "failed"
			state.Status.State = updatecontract.UpdaterStateCritical
			return fmt.Errorf("installation failed and automatic rollback failed")
		}
		summary.RollbackResult = "succeeded"
		state.Status.InstalledVersion = backup.SourceVersion
		state.Status.CurrentMigration = backup.SourceMigration
		_ = s.auditEvent(state, "automatic_pre_exposure_rollback_completed")
		return fmt.Errorf("installation failed; automatic rollback succeeded")
	}
	state.Prepared = nil
	state.Status.PreparedVersion = ""
	state.Status.InstalledVersion = manifest.ReworkVersion
	state.Status.CurrentMigration = manifest.MigrationMax
	state.Status.State = updatecontract.UpdaterStateSucceeded
	return nil
}

func (s *Service) resumeUnchangedSource(summary *updatecontract.OperationSummary, state *persistedState, migration int, failure string) error {
	ctx, cancel := context.WithTimeout(context.Background(), s.policy.operationTimeout())
	defer cancel()
	currentMigration, err := s.currentMigration(ctx)
	if err == nil && currentMigration != migration {
		err = fmt.Errorf("source schema changed")
	}
	if err == nil {
		err = s.runDocker(ctx, nil, io.Discard, s.composeArgs("up", "-d", "--no-deps", "--force-recreate", s.policy.ApplicationService)...)
	}
	if err == nil {
		err = s.validateDeployment(ctx, migration)
	}
	if err != nil {
		state.Status.State = updatecontract.UpdaterStateCritical
		summary.RollbackResult = "failed"
		return fmt.Errorf("%s; unchanged source restart failed; recovery required", failure)
	}
	summary.RollbackResult = "succeeded"
	return fmt.Errorf("%s; unchanged source restarted without database restore", failure)
}

func (s *Service) rollback(ctx context.Context, version string, state *persistedState) error {
	backup := state.Backup
	if backup == nil || backup.SourceVersion != version {
		return fmt.Errorf("recorded rollback backup is unavailable")
	}
	currentMigration, err := s.preflightRollback(ctx)
	if err != nil {
		return err
	}
	if currentMigration != backup.SourceMigration {
		return fmt.Errorf("manual rollback blocked because database migrations changed")
	}
	if state.Status.State == updatecontract.UpdaterStateCritical || state.Recovery != nil && state.Recovery.Phase != recoveryCompleted {
		return fmt.Errorf("manual rollback blocked because database recovery is incomplete")
	}
	if err := s.restoreApplication(ctx, backup); err != nil {
		state.Status.State = updatecontract.UpdaterStateCritical
		return fmt.Errorf("manual rollback failed")
	}
	state.Status.InstalledVersion = backup.SourceVersion
	state.Status.CurrentMigration = backup.SourceMigration
	state.Status.RollbackVersion = ""
	state.Status.State = updatecontract.UpdaterStateSucceeded
	return nil
}

// recover restores only the updater-recorded pre-install snapshot. It is the
// explicit destructive path for a successful schema-advancing installation.
func (s *Service) recover(ctx context.Context, version string, state *persistedState) error {
	backup := state.Backup
	if backup == nil || backup.SourceVersion != version || state.Status.RollbackVersion != version {
		return fmt.Errorf("recorded recovery backup is unavailable")
	}
	state.Status.State = updatecontract.UpdaterStateCritical
	if state.Recovery == nil || state.Recovery.Phase == recoveryPreparing || state.Recovery.Phase == recoveryCompleted || state.Recovery.Phase == recoverySourceStarting {
		return fmt.Errorf("verified prepared rescue required")
	}
	if err := s.validateRecoveryBackup(state.Recovery.Rescue); err != nil {
		return fmt.Errorf("recorded rescue backup is invalid")
	}
	if err := s.validateRecoveryBackup(backup); err != nil {
		return fmt.Errorf("recorded recovery backup is invalid")
	}
	if err := s.preflightRecovery(ctx); err != nil {
		return fmt.Errorf("recovery preflight failed")
	}
	if err := s.pullAndVerifyRecordedImage(ctx, backup.SourceDigest); err != nil {
		return err
	}
	if err := s.auditEvent(state, "destructive_recovery_authorized"); err != nil {
		return fmt.Errorf("recovery audit failed")
	}
	if err := s.restoreImmediate(ctx, backup, true, state); err != nil {
		return fmt.Errorf("database recovery failed")
	}
	if err := s.validateRunningApplicationImage(ctx, backup.SourceDigest); err != nil {
		return fmt.Errorf("recovered application image validation failed")
	}
	state.Prepared = nil
	state.Status.PreparedVersion = ""
	state.Status.InstalledVersion = backup.SourceVersion
	state.Status.CurrentMigration = backup.SourceMigration
	state.Recovery.Phase = recoveryCompleted
	state.Status.State = updatecontract.UpdaterStateSucceeded
	return nil
}

func (s *Service) approvedManifest(ctx context.Context, version string, currentMigration int) (*updatecontract.Manifest, error) {
	data, err := s.fetcher.Fetch(ctx, version)
	if err != nil {
		return nil, err
	}
	manifest, err := updatecontract.Parse(data, s.policy.TrustedImageRepository)
	if err != nil {
		return nil, fmt.Errorf("release manifest validation failed")
	}
	if manifest.ReworkVersion != version || manifest.Compatibility != updatecontract.CompatibilityApproved {
		return nil, fmt.Errorf("release is not approved")
	}
	if semver.Compare("v"+Version, "v"+manifest.MinimumUpdaterVersion) < 0 {
		return nil, fmt.Errorf("release requires a newer updater")
	}
	if currentMigration < manifest.MigrationMin || currentMigration > manifest.MigrationMax {
		return nil, fmt.Errorf("installed migration state is outside the release compatibility range")
	}
	return manifest, nil
}

func (s *Service) finish(summary updatecontract.OperationSummary, operationErr error, state *persistedState) {
	summary.FinishedAt = s.now().UTC()
	state.Status.Busy = false
	if operationErr != nil {
		summary.Result = "failed"
		summary.Error = safeOperationError(operationErr)
		state.Status.LastError = summary.Error
		if state.Status.State != updatecontract.UpdaterStateCritical {
			state.Status.State = updatecontract.UpdaterStateFailed
		}
	} else {
		summary.Result = "succeeded"
		state.Status.LastError = ""
		switch summary.Action {
		case updatecontract.OperationPrepareRecovery:
			state.Status.State = updatecontract.UpdaterStateCritical
		case updatecontract.OperationPrepare:
			state.Status.State = updatecontract.UpdaterStatePrepared
		default:
			state.Status.State = updatecontract.UpdaterStateSucceeded
		}
	}
	if err := s.store.audit(summary); err != nil {
		summary.Result = "failed"
		summary.Error = "Updater audit persistence failed."
		state.Status.State = updatecontract.UpdaterStateCritical
		state.Status.LastError = summary.Error
	}
	if state.Status.State == updatecontract.UpdaterStateCritical {
		ctx, cancel := context.WithTimeout(context.Background(), s.policy.operationTimeout())
		if err := s.quiesceApplication(ctx); err != nil {
			state.Status.LastError = "Recovery required; application quiescence could not be verified."
		}
		cancel()
	}
	state.Status.LastAttempt = &summary
	if summary.Action == updatecontract.OperationRollback || summary.Action == updatecontract.OperationRecover {
		state.Status.LastRollback = &summary
	}
	if err := s.store.save(*state); err != nil {
		ctx, cancel := context.WithTimeout(context.Background(), s.policy.operationTimeout())
		_ = s.quiesceApplication(ctx)
		cancel()
		failed := state.Status
		failed.Healthy = false
		failed.Busy = false
		failed.State = updatecontract.UpdaterStateCritical
		failed.LastError = "Updater state persistence failed."
		if failed.LastAttempt != nil {
			failed.LastAttempt.Result = "failed"
			failed.LastAttempt.Error = failed.LastError
		}
		if failed.LastRollback != nil {
			failed.LastRollback.Result = "failed"
			failed.LastRollback.Error = failed.LastError
		}
		s.statusMu.Lock()
		s.statusErr = &failed
		s.statusMu.Unlock()
		return
	}
	s.statusMu.Lock()
	s.statusErr = nil
	s.statusMu.Unlock()
}

func newOperationID() (string, error) {
	data := make([]byte, 12)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return "upd-" + hex.EncodeToString(data), nil
}

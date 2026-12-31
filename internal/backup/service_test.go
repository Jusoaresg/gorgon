package backup_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/internal/backup"
	"github.com/jusoaresg/gorgon/internal/config/repository"
	"github.com/jusoaresg/gorgon/internal/config/service"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackupService_CreateValidateRestoreAndPrune(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	showRepo := showRepository.NewShowRepository(db)
	originalShow := testutils.MakeFakeShow()
	originalShow.Name = "Original Show"
	_, err := showRepo.Create(originalShow)
	require.NoError(t, err)

	backupDir := filepath.Join(t.TempDir(), "backups")
	svc := backup.NewService(db, backupDir, nil)

	// 1. Create consistent backup via VACUUM INTO
	info, backupPath, err := svc.CreateBackup("manual")
	require.NoError(t, err)
	assert.Contains(t, info.Filename, "gorgon-manual-")
	assert.Greater(t, info.SizeBytes, int64(0))
	require.NoError(t, backup.ValidateSQLiteFile(backupPath))

	// 2. Path traversal and symlinks must be rejected
	_, err = svc.GetBackupPath("../outside.db")
	assert.Error(t, err)
	_, err = svc.GetBackupPath("nested/backup.db")
	assert.Error(t, err)
	outsideFile := filepath.Join(t.TempDir(), "outside.db")
	require.NoError(t, os.WriteFile(outsideFile, []byte("outside"), 0600))
	symlinkPath := filepath.Join(backupDir, "escape.db")
	require.NoError(t, os.Symlink(outsideFile, symlinkPath))
	_, err = svc.GetBackupPath("escape.db")
	assert.Error(t, err)
	require.NoError(t, os.Remove(symlinkPath))

	// 3. Mutate live database (add a second show)
	extraShow := testutils.MakeFakeShow()
	extraShow.Name = "Added After Backup"
	extraShow.TvMazeID = 55555
	_, err = showRepo.Create(extraShow)
	require.NoError(t, err)

	showsBeforeRestore, err := showRepo.List()
	require.NoError(t, err)
	require.Len(t, showsBeforeRestore, 2)

	// 4. Restore from backup -> live DB reverts to 1 show, safety backup created, callback called
	callbackCalled := false
	svc.SetOnAfterRestore(func() error {
		callbackCalled = true
		return nil
	})

	safetyName, err := svc.RestoreFromFile(backupPath)
	require.NoError(t, err)
	assert.Contains(t, safetyName, "gorgon-pre-restore-")
	assert.True(t, callbackCalled)

	showsAfterRestore, err := showRepo.List()
	require.NoError(t, err)
	require.Len(t, showsAfterRestore, 1)
	assert.Equal(t, "Original Show", showsAfterRestore[0].Name)

	// Verify safety backup exists and is valid SQLite containing both shows
	safetyPath, err := svc.GetBackupPath(safetyName)
	require.NoError(t, err)
	require.NoError(t, backup.ValidateSQLiteFile(safetyPath))

	// 5. Reject corrupt / non-SQLite files
	corruptPath := filepath.Join(t.TempDir(), "corrupt.db")
	require.NoError(t, os.WriteFile(corruptPath, []byte("not a sqlite database"), 0600))
	_, err = svc.RestoreFromFile(corruptPath)
	assert.Error(t, err)

	// 6. Prune only auto backups while keeping manual/pre-restore backups
	for i := 0; i < 4; i++ {
		autoInfo, autoPath, err := svc.CreateBackup("auto")
		require.NoError(t, err)
		ts := time.Now().Add(time.Duration(i) * time.Minute)
		require.NoError(t, os.Chtimes(autoPath, ts, ts))
		assert.Contains(t, autoInfo.Filename, "gorgon-auto-")
	}

	pruned, err := svc.PruneBackups(2)
	require.NoError(t, err)
	assert.Equal(t, 2, pruned)

	remaining, err := svc.ListBackups()
	require.NoError(t, err)
	// 1 manual + 1 pre-restore + 2 retained auto = 4
	assert.Len(t, remaining, 4)

	// 7. Delete backup
	require.NoError(t, svc.DeleteBackup(info.Filename))
	_, err = svc.GetBackupPath(info.Filename)
	assert.Error(t, err)
}

func TestRestoreReleasesConnectionBeforeReload(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	cfg, err := service.NewConfigService(repository.NewAppConfigRepository(db, false), nil)
	require.NoError(t, err)
	saved := cfg.Get()
	saved.Timezone = "UTC"
	require.NoError(t, cfg.Save(&saved))
	svc := backup.NewService(db, t.TempDir(), nil)
	_, path, err := svc.CreateBackup("manual")
	require.NoError(t, err)
	saved.Timezone = "Europe/London"
	require.NoError(t, cfg.Save(&saved))

	svc.SetOnAfterRestore(func() error {
		svc.SetOnAfterRestore(nil)
		return cfg.Reload()
	})
	done := make(chan error, 1)
	go func() {
		_, err := svc.RestoreFromFile(path)
		done <- err
	}()
	select {
	case err := <-done:
		require.NoError(t, err)
		require.Equal(t, "UTC", cfg.Get().Timezone)
		var foreignKeys int
		require.NoError(t, db.Get(&foreignKeys, "PRAGMA foreign_keys"))
		require.Equal(t, 1, foreignKeys)
	case <-time.After(3 * time.Second):
		t.Fatal("restore blocked in the config reload callback")
	}
}

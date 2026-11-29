package androidcore

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/store"
)

// ShareSecretDirectory is the private directory of the share identity. It lives
// inside the app-core data directory, which the host places in
// noBackupFilesDir, so the share token and certificate never enter a backup.
const ShareSecretDirectory = "lan-share"

// OpenShareSecrets opens the share-only secret backend. Only the certificate
// private key and the v1 token of a valid share ID are accepted; gateway
// passwords, TOTP seeds and session records keep the existing memory policy.
// A corrupt file is an error: a share identity that cannot be read must not be
// silently recreated behind the user's back.
func OpenShareSecrets(directory string) (store.SecretStore, error) {
	if !filepath.IsAbs(directory) {
		return nil, errors.New("分享身份目录必须是绝对路径")
	}
	dir := filepath.Join(directory, ShareSecretDirectory)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	file, err := store.NewFileSecrets(dir)
	if err != nil {
		return nil, err
	}
	return store.RoutedSecrets{Share: store.ShareSecrets{Backend: file}, Other: store.NewMemorySecrets()}, nil
}

// PrepareShareStartup applies the Android startup policy: an enabled share is
// turned into a paused one before any restore or background reconcile runs. The
// share keeps its ID, certificate, token and device table; only the automatic
// listen is suppressed until the user resumes explicitly. A failed write is
// returned so the core refuses to start instead of restoring a listener the
// policy forbids.
func PrepareShareStartup(st *store.Store) (bool, error) {
	if st == nil {
		return false, errors.New("配置存储不可用")
	}
	share := st.Config().Settings.LANShare
	if !share.Enabled || share.Paused {
		return false, nil
	}
	if _, _, err := st.Commit(0, func(cfg *model.Config) error {
		cfg.Settings.LANShare.Paused = true
		return nil
	}); err != nil {
		return false, err
	}
	return true, nil
}

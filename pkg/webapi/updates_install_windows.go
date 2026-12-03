//go:build windows

package webapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/chrissnell/graywolf/pkg/updatescheck"
)

func canServerInstallUpdate() bool { return true }

func downloadAndLaunchUpdate(ctx context.Context, snap updatescheck.Status) (string, error) {
	if !updatescheck.IsAllowedDownloadURL(snap.DownloadURL) {
		return "", errors.New("disallowed update download URL")
	}

	ext := strings.ToLower(filepath.Ext(snap.AssetName))
	if ext != ".exe" && ext != ".zip" {
		ext = strings.ToLower(filepath.Ext(snap.DownloadURL))
	}
	if ext != ".exe" && ext != ".zip" {
		return "", fmt.Errorf("unsupported Windows update asset: %s", snap.AssetName)
	}

	destPath := filepath.Join(os.TempDir(), "graywolf-update-"+sanitizeUpdateVersion(snap.Latest)+ext)
	partPath := destPath + ".part"

	client := &http.Client{
		Timeout: 5 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects downloading update")
			}
			if !updatescheck.IsAllowedDownloadURL(req.URL.String()) {
				return fmt.Errorf("blocked redirect to %s", req.URL.Hostname())
			}
			return nil
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, snap.DownloadURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "graywolf-updater")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download update: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("download update: HTTP %d", resp.StatusCode)
	}

	_ = os.Remove(partPath)
	out, err := os.Create(partPath)
	if err != nil {
		return "", fmt.Errorf("create temp installer: %w", err)
	}
	cleanupPart := true
	defer func() {
		if cleanupPart {
			_ = out.Close()
			_ = os.Remove(partPath)
		}
	}()

	written, err := io.Copy(out, resp.Body)
	if err != nil {
		return "", fmt.Errorf("write installer: %w", err)
	}
	if written < 1024 {
		return "", fmt.Errorf("downloaded update looks truncated (%d bytes)", written)
	}

	if _, err := out.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	var hdr [4]byte
	if _, err := io.ReadFull(out, hdr[:]); err != nil {
		return "", fmt.Errorf("verify installer header: %w", err)
	}
	if !verifyUpdateMagic(ext, hdr[:]) {
		return "", fmt.Errorf("downloaded file does not match expected %s signature", ext)
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(partPath, destPath); err != nil {
		return "", fmt.Errorf("stage installer: %w", err)
	}
	cleanupPart = false

	cmd := exec.Command("cmd", "/C", "start", "", destPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("launch installer: %w", err)
	}
	return destPath, nil
}

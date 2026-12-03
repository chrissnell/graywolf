//go:build !windows

package webapi

import (
	"context"

	"github.com/chrissnell/graywolf/pkg/updatescheck"
)

func canServerInstallUpdate() bool { return false }

func downloadAndLaunchUpdate(_ context.Context, _ updatescheck.Status) (string, error) {
	return "", errInstallUnsupported
}

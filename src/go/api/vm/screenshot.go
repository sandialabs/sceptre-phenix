package vm

import (
	"context"
	"errors"
	"fmt"
	"time"

	"phenix/api/experiment"
	"phenix/util/mm"
)

// FullScreenshotSize is the size that SaveScreenshot asks minimega for: the largest that phenix allows. minimega only
// makes a larger screen smaller, so the screenshot of a screen up to this size is the full size.
const FullScreenshotSize = "4096"

// screenshotTimeLayout is the UTC time in the name of a saved screenshot.
const screenshotTimeLayout = "20060102-150405"

// ScreenshotFileName returns the file name of a screenshot of the VM taken at now: <vm>-<YYYYMMDD-HHMMSS>.png, with
// the UTC time.
func ScreenshotFileName(vmName string, now time.Time) string {
	return fmt.Sprintf("%s-%s.png", vmName, now.UTC().Format(screenshotTimeLayout))
}

// ErrNoScreenshot is the error of SaveScreenshot when minimega gives no image.
var ErrNoScreenshot = errors.New("minimega gave no screenshot")

// SaveScreenshot takes a full-size screenshot of the running VM and saves it as a PNG in the experiment's files
// directory, at screenshots/<name>, where ScreenshotFileName gives the name. It never replaces a file (see
// experiment.WriteNewFile). It returns the path of the file, relative to the files directory. It refuses a VM that is
// not running (ErrVMNotRunning) or that is a firecracker VM (ErrNotSupported). Once ctx is done, a minimega command not
// yet sent gives up.
func SaveScreenshot(ctx context.Context, expName, vmName string, now time.Time) (string, error) {
	v, err := Get(ctx, expName, vmName)
	if err != nil {
		return "", fmt.Errorf("getting VM details: %w", err)
	}

	if !v.Running {
		return "", ErrVMNotRunning
	}

	if v.IsFirecracker() {
		return "", NotSupportedError("taking a screenshot")
	}

	png, err := mm.GetVMScreenshot(
		mm.NS(expName), mm.VMName(vmName), mm.ScreenshotSize(FullScreenshotSize), mm.Context(ctx),
	)
	if err != nil {
		return "", fmt.Errorf("getting VM screenshot: %w", err)
	}

	if len(png) == 0 {
		return "", ErrNoScreenshot
	}

	saved, err := experiment.WriteNewFile(expName, "screenshots/"+ScreenshotFileName(vmName, now), png)
	if err != nil {
		return "", fmt.Errorf("saving VM screenshot: %w", err)
	}

	return saved, nil
}

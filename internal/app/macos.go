package app

import (
	"fmt"
	"os/exec"
	"time"
)

// MacFindMy controls FindMy.app using standard macOS command-line tools.
// It must run inside the logged-in user's GUI session (e.g. a LaunchAgent),
// otherwise `open` cannot start the app.
type MacFindMy struct{}

const processName = "FindMy"

// Running reports whether a FindMy process exists for any user.
func (MacFindMy) Running() bool {
	return exec.Command("pgrep", "-x", processName).Run() == nil
}

// Launch starts FindMy.app without bringing it to the foreground.
func (MacFindMy) Launch() error {
	if out, err := exec.Command("open", "-g", "-a", processName).CombinedOutput(); err != nil {
		return fmt.Errorf("open -g -a %s: %w: %s", processName, err, out)
	}
	return nil
}

// Restart terminates FindMy.app and launches it again.
func (m MacFindMy) Restart() error {
	_ = exec.Command("killall", processName).Run() // not running is fine
	for i := 0; i < 10 && m.Running(); i++ {
		time.Sleep(500 * time.Millisecond)
	}
	return m.Launch()
}

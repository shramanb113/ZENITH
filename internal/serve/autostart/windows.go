//go:build windows

package autostart

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"unicode/utf16"
)

const taskName = "ZenithWatch"

type windowsManager struct{}

func newManager() Manager { return &windowsManager{} }

// maxTaskRun is the longest /TR value schtasks accepts.
const maxTaskRun = 261

// taskRun is the command line the task runs.
func taskRun(execPath string, args []string) string {
	line := `"` + execPath + `" watch start`
	for _, a := range args {
		line += " " + syscall.EscapeArg(a)
	}
	return line
}

func (m *windowsManager) Install(execPath string, args ...string) error {
	run := taskRun(execPath, args)
	if n := len(utf16.Encode([]rune(run))); n > maxTaskRun {
		return fmt.Errorf("the auto-start command is %d characters and Task Scheduler takes at most %d; shorten the paths or flags", n, maxTaskRun)
	}
	cmd := exec.Command("schtasks",
		"/Create",
		"/TN", taskName,
		"/SC", "ONLOGON",
		"/DELAY", "0000:30",
		"/TR", run,
		"/F",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("schtasks create: %w\n%s", err, out)
	}
	return nil
}

func (m *windowsManager) Uninstall() error {
	cmd := exec.Command("schtasks", "/Delete", "/TN", taskName, "/F")
	out, err := cmd.CombinedOutput()
	if err != nil {
		lower := strings.ToLower(string(out))
		if strings.Contains(lower, "cannot find") || strings.Contains(lower, "does not exist") {
			return nil
		}
		return fmt.Errorf("schtasks delete: %w\n%s", err, out)
	}
	return nil
}

func (m *windowsManager) IsInstalled() (bool, error) {
	err := exec.Command("schtasks", "/Query", "/TN", taskName).Run()
	return err == nil, nil
}

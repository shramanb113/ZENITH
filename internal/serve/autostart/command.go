package autostart

import (
	"encoding/xml"
	"fmt"
	"strings"
)

// The service files are generated here, outside the per-OS files, so that they
// are tested on every platform.

func plistContent(execPath string, args []string) string {
	var argv strings.Builder
	for _, a := range append([]string{execPath, "watch", "start"}, args...) {
		argv.WriteString("        <string>")
		_ = xml.EscapeText(&argv, []byte(a)) // a Builder does not fail
		argv.WriteString("</string>\n")
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>com.zenith.watch</string>
    <key>ProgramArguments</key>
    <array>
%s    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>KeepAlive</key>
    <false/>
</dict>
</plist>
`, argv.String())
}

// systemdEscape escapes what systemd interprets inside a double-quoted word.
var systemdEscape = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "\n", `\n`, "\r", `\r`)

func serviceContent(execPath string, args []string) string {
	// systemd expands $VAR in arguments, not in the program path.
	line := `"` + systemdEscape.Replace(execPath) + `" watch start`
	for _, a := range args {
		line += ` "` + strings.ReplaceAll(systemdEscape.Replace(a), "$", "$$") + `"`
	}
	return fmt.Sprintf(`[Unit]
Description=ZENITH watch daemon
After=network.target

[Service]
Type=simple
ExecStart=%s
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
`, line)
}

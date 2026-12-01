package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// After-download scan: an opt-in setting, off by default. When on, Sail runs the one program the user chose on each
// file it finished, without a shell and with the file path as a single argument. A non-zero exit code is shown as a
// warning on the download; the file is never deleted, moved or changed by Sail.
const scanTimeout = 15 * time.Minute

func splitScanArguments(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote, has := false, false
	for _, r := range s {
		switch {
		case r == '"':
			inQuote, has = !inQuote, true
		case (r == ' ' || r == '\t') && !inQuote:
			if has {
				out = append(out, cur.String())
				cur.Reset()
				has = false
			}
		default:
			cur.WriteRune(r)
			has = true
		}
	}
	if has {
		out = append(out, cur.String())
	}
	return out
}

func validateScanSettings(enabled bool, program, arguments string) error {
	if !enabled {
		return nil
	}
	if len(program) > 1024 || len(arguments) > 1024 {
		return errors.New("The scan program path or arguments are too long")
	}
	if !filepath.IsAbs(program) {
		return errors.New("Enter the full path of the scan program")
	}
	st, e := os.Stat(program)
	if e != nil || !st.Mode().IsRegular() {
		return errors.New("The scan program was not found")
	}
	switch strings.ToLower(filepath.Ext(program)) {
	case ".bat", ".cmd", ".ps1", ".vbs", ".js", ".wsf", ".sh":
		return errors.New("Choose a scanner program, not a script")
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0111 == 0 {
		return errors.New("The scan program is not executable")
	}
	if !strings.Contains(arguments, "{file}") {
		return errors.New("The arguments must contain {file}")
	}
	return nil
}

func (a *App) saveScanSettings(enabled bool, program, arguments string) error {
	program, arguments = strings.TrimSpace(program), strings.TrimSpace(arguments)
	if enabled && arguments == "" {
		arguments = "{file}"
	}
	if e := validateScanSettings(enabled, program, arguments); e != nil {
		return e
	}
	oldE, oldP, oldA := a.state.ScanEnabled, a.state.ScanProgram, a.state.ScanArguments
	a.state.ScanEnabled, a.state.ScanProgram, a.state.ScanArguments = enabled, program, arguments
	if e := a.save(); e != nil {
		a.state.ScanEnabled, a.state.ScanProgram, a.state.ScanArguments = oldE, oldP, oldA
		return e
	}
	return nil
}

// runScan runs the chosen program on a finished file and records the result on the job. Caller does not hold a.mu.
func (a *App) runScan(jobID, path, program, arguments string) {
	result, code := scanProgram(program, arguments, path)
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, j := range a.state.Jobs {
		if j.ID == jobID {
			j.ScanResult, j.ScanCode = result, code
			break
		}
	}
	sailLogC("SCAN", "scan: %s finished with result %s (exit code %d)", filepath.Base(path), result, code)
	a.save()
}

func scanProgram(program, arguments, path string) (string, int) {
	ctx, cancel := context.WithTimeout(context.Background(), scanTimeout)
	defer cancel()
	var args []string
	for _, arg := range splitScanArguments(arguments) {
		args = append(args, strings.ReplaceAll(arg, "{file}", path))
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = filepath.Dir(path)
	quietProcess(cmd)
	err := cmd.Run()
	if err == nil {
		return "clean", 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return "problem", exit.ExitCode()
	}
	sailLogC("SCAN", "scan: the program could not run: %s", strconv.Quote(err.Error()))
	return "error", -1
}

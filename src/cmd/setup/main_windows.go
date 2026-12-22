//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

// Sail Setup and Uninstall in one program. Setup installs the portable package for the current Windows user, so no
// administrator rights are needed and Sail can update itself in its own folder. Uninstall is a copy of this program.

//go:embed payload.zip
var payload []byte

var version = "0.10.0 Beta build 5" // set by the packaging script with -ldflags -X

const uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\Sail`

var user32 = syscall.NewLazyDLL("user32.dll")
var kernel32 = syscall.NewLazyDLL("kernel32.dll")
var shell32 = syscall.NewLazyDLL("shell32.dll")
var ole32 = syscall.NewLazyDLL("ole32.dll")

var lang = "en"

func box(title, text string, flags uintptr) int {
	if lang == "ar" {
		flags |= 0x100000 | 0x80000 // right to left reading
	}
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(text)
	r, _, _ := user32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), flags|0x10000)
	return int(r)
}

func askYesNo(title, text string) bool { return box(title, text, 0x4|0x20) == 6 }

func main() {
	id, _, _ := kernel32.NewProc("GetUserDefaultUILanguage").Call()
	lang = langFromWindows(uint16(id))
	uninstall, uninstallRun := false, ""
	for _, a := range os.Args[1:] {
		switch {
		case strings.HasPrefix(a, "/lang="):
			if c := strings.TrimPrefix(a, "/lang="); knownLang(c) {
				lang = c
			}
		case a == "/uninstall":
			uninstall = true
		case strings.HasPrefix(a, "/uninstall-run="):
			uninstallRun = strings.TrimPrefix(a, "/uninstall-run=")
		}
	}
	self, _ := os.Executable()
	if strings.EqualFold(filepath.Base(self), "Uninstall.exe") {
		uninstall = true
	}
	var err error
	title := say(lang, "title")
	switch {
	case uninstallRun != "":
		title = say(lang, "titleRemove")
		err = removeRun(uninstallRun, self)
	case uninstall:
		title = say(lang, "titleRemove")
		err = removeStart(self)
	default:
		err = install()
	}
	if err != nil {
		box(title, say(lang, "failed")+"\n\n"+err.Error(), 0x10)
		os.Exit(1)
	}
}

func known(csidl uintptr) string {
	buf := make([]uint16, 520)
	r, _, _ := shell32.NewProc("SHGetFolderPathW").Call(0, csidl, 0, 0, uintptr(unsafe.Pointer(&buf[0])))
	if r != 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

func installDir() string {
	if k, e := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE); e == nil {
		defer k.Close()
		if v, _, e := k.GetStringValue("InstallLocation"); e == nil && filepath.IsAbs(v) {
			if _, e := os.Stat(filepath.Join(v, "Sail.exe")); e == nil {
				return v
			}
		}
	}
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Sail")
}

// inUse reports whether the file cannot be opened for writing, which is how Windows shows that the program is running.
func inUse(path string) bool {
	if _, e := os.Stat(path); e != nil {
		return false
	}
	f, e := os.OpenFile(path, os.O_WRONLY, 0)
	if e != nil {
		return true
	}
	f.Close()
	return false
}

func install() error {
	title := say(lang, "title")
	if len(payload) < 1000 {
		return errors.New("this Setup does not contain the Sail package")
	}
	if os.Getenv("LOCALAPPDATA") == "" {
		return errors.New("LOCALAPPDATA is not set")
	}
	dir := installDir()
	// The Sail-styled wizard is the installer UI; the MessageBox flow below is only a fallback if the
	// wizard window cannot be created.
	if err := runWizard(dir); err == nil {
		return nil
	}
	if box(title, say(lang, "install", "{version}", version, "{dir}", dir), 0x1|0x20) != 1 {
		return nil
	}
	if inUse(filepath.Join(dir, "Sail.exe")) {
		box(title, say(lang, "running"), 0x30)
		return nil
	}
	desktop := askYesNo(title, say(lang, "desktop"))
	startup := askYesNo(title, say(lang, "startup"))
	torrents := askYesNo(title, say(lang, "torrents"))
	zr, e := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if e != nil {
		return e
	}
	if e := os.MkdirAll(dir, 0755); e != nil {
		return e
	}
	if _, e := extractPackage(zr, dir); e != nil {
		return e
	}
	self, _ := os.Executable()
	if e := copyFile(self, filepath.Join(dir, "Uninstall.exe")); e != nil {
		return e
	}
	exe := filepath.Join(dir, "Sail.exe")
	if p := known(0x2); p != "" { // the user's Start menu Programs folder
		if e := makeShortcut(filepath.Join(p, "Sail.lnk"), exe, dir); e != nil {
			return e
		}
	}
	if desktop {
		if p := known(0x10); p != "" {
			makeShortcut(filepath.Join(p, "Sail.lnk"), exe, dir)
		}
	}
	if e := writeUninstallEntry(dir, exe); e != nil {
		return e
	}
	sailOption(exe, "startup", startup)
	sailOption(exe, "torrents", torrents)
	if askYesNo(title, say(lang, "done", "{version}", version)) {
		cmd := exec.Command(exe)
		cmd.Dir = dir
		cmd.Start()
	}
	return nil
}

// sailOption switches Start with Windows or the magnet/.torrent association with the program's own code, so Setup and
// Sail's own settings page always write exactly the same entries.
func sailOption(exe, name string, on bool) {
	v := "off"
	if on {
		v = "on"
	}
	cmd := exec.Command(exe, "--sail-setup-option", name, v)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if cmd.Start() != nil {
		return
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		cmd.Process.Kill()
	}
}

func copyFile(src, dst string) error {
	b, e := os.ReadFile(src)
	if e != nil {
		return e
	}
	tmp := dst + ".setup-new"
	if e := os.WriteFile(tmp, b, 0755); e != nil {
		return e
	}
	os.Remove(dst)
	return os.Rename(tmp, dst)
}

func writeUninstallEntry(dir, exe string) error {
	k, _, e := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE)
	if e != nil {
		return e
	}
	defer k.Close()
	for _, kv := range [][2]string{
		{"DisplayName", "Sail"}, {"DisplayVersion", version}, {"Publisher", "PandaBoss70"},
		{"InstallLocation", dir}, {"DisplayIcon", exe},
		{"UninstallString", `"` + filepath.Join(dir, "Uninstall.exe") + `"`},
		{"URLInfoAbout", "https://github.com/PandaBoss70/Sail"},
	} {
		if e := k.SetStringValue(kv[0], kv[1]); e != nil {
			return e
		}
	}
	k.SetDWordValue("NoModify", 1)
	k.SetDWordValue("NoRepair", 1)
	return nil
}

type guid struct {
	A uint32
	B uint16
	C uint16
	D [8]byte
}

// makeShortcut writes a .lnk file through the Windows shell (IShellLinkW and IPersistFile).
func makeShortcut(lnk, target, workDir string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("shortcut: %v", r)
		}
	}()
	ole32.NewProc("CoInitializeEx").Call(0, 2)
	clsid := guid{0x00021401, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidLink := guid{0x000214F9, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidFile := guid{0x0000010B, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	var link uintptr
	if hr, _, _ := ole32.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&clsid)), 0, 1, uintptr(unsafe.Pointer(&iidLink)), uintptr(unsafe.Pointer(&link))); hr != 0 || link == 0 {
		return fmt.Errorf("the shell could not create a shortcut (0x%x)", hr)
	}
	vt := func(obj uintptr) *[22]uintptr {
		return (*[22]uintptr)(unsafe.Pointer(*(*uintptr)(unsafe.Pointer(obj))))
	}
	defer syscall.SyscallN(vt(link)[2], link) // Release
	str := func(s string) uintptr { p, _ := syscall.UTF16PtrFromString(s); return uintptr(unsafe.Pointer(p)) }
	if hr, _, _ := syscall.SyscallN(vt(link)[20], link, str(target)); hr != 0 { // SetPath
		return fmt.Errorf("shortcut target refused (0x%x)", hr)
	}
	syscall.SyscallN(vt(link)[9], link, str(workDir))    // SetWorkingDirectory
	syscall.SyscallN(vt(link)[7], link, str("Sail"))     // SetDescription
	syscall.SyscallN(vt(link)[17], link, str(target), 0) // SetIconLocation
	var file uintptr
	if hr, _, _ := syscall.SyscallN(vt(link)[0], link, uintptr(unsafe.Pointer(&iidFile)), uintptr(unsafe.Pointer(&file))); hr != 0 || file == 0 {
		return fmt.Errorf("the shell could not save the shortcut (0x%x)", hr)
	}
	defer syscall.SyscallN(vt(file)[2], file)
	if hr, _, _ := syscall.SyscallN(vt(file)[6], file, str(lnk), 1); hr != 0 { // Save
		return fmt.Errorf("the shortcut %s could not be saved (0x%x)", lnk, hr)
	}
	return nil
}

// removeStart runs from the installed Uninstall.exe. A program cannot delete itself while it runs, so it starts a copy
// from the temp folder and exits.
func removeStart(self string) error {
	dir := filepath.Dir(self)
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("Sail-Uninstall-%d.exe", os.Getpid()))
	if e := copyFile(self, tmp); e != nil {
		return e
	}
	cmd := exec.Command(tmp, "/uninstall-run="+dir, "/lang="+lang)
	return cmd.Start()
}

func removeRun(dir, self string) error {
	title := say(lang, "titleRemove")
	// Only the folder recorded by Setup, holding Sail.exe, is ever removed.
	k, e := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE)
	if e != nil {
		return errors.New("Sail is not registered as installed for this Windows user")
	}
	rec, _, e := k.GetStringValue("InstallLocation")
	k.Close()
	if e != nil || !strings.EqualFold(filepath.Clean(rec), filepath.Clean(dir)) || !strings.EqualFold(filepath.Base(dir), "Sail") {
		return errors.New("the install folder does not match the record made by Setup, so nothing was removed")
	}
	if _, e := os.Stat(filepath.Join(dir, "Sail.exe")); e != nil {
		return errors.New("Sail.exe was not found in the install folder, so nothing was removed")
	}
	if !askYesNo(title, say(lang, "uninstall")) {
		return nil
	}
	if inUse(filepath.Join(dir, "Sail.exe")) {
		box(title, say(lang, "running"), 0x30)
		return nil
	}
	deleteData := askYesNo(title, say(lang, "deleteData"))
	exe := filepath.Join(dir, "Sail.exe")
	sailOption(exe, "startup", false)
	sailOption(exe, "torrents", false)
	for _, csidl := range []uintptr{0x2, 0x10} {
		if p := known(csidl); p != "" {
			os.Remove(filepath.Join(p, "Sail.lnk"))
		}
	}
	// Only files Setup itself installed are removed. Anything else the user kept in the folder
	// (downloaded files included) is left untouched, and the folder then stays.
	known := map[string]bool{}
	for _, n := range []string{"Sail.exe", "Uninstall.exe", "sail-portable.txt", "Browser-Extension", "LICENSE", "README.md", "CHANGELOG.md", "SECURITY.md", "THIRD_PARTY.md", "SOURCE-OFFER.txt", "INSTALL-AND-CONNECT.md"} {
		known[strings.ToLower(n)] = true
	}
	entries, _ := os.ReadDir(dir)
	for _, en := range entries {
		if strings.EqualFold(en.Name(), "SailData") {
			if deleteData {
				os.RemoveAll(filepath.Join(dir, en.Name()))
			}
			continue
		}
		if known[strings.ToLower(en.Name())] {
			os.RemoveAll(filepath.Join(dir, en.Name()))
		}
	}
	os.Remove(dir) // only succeeds when empty (SailData kept means it stays)
	registry.DeleteKey(registry.CURRENT_USER, uninstallKey)
	if strings.Contains(self, "Sail-Uninstall-") {
		p, _ := syscall.UTF16PtrFromString(self)
		kernel32.NewProc("MoveFileExW").Call(uintptr(unsafe.Pointer(p)), 0, 4) // delete at the next restart
	}
	box(title, say(lang, "removed"), 0x40)
	return nil
}

package syncengine

import (
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// appmodelErrorNoPackage is what Windows reports to a process without package
// identity: every build except the Microsoft Store's.
const appmodelErrorNoPackage = windows.Errno(15700)

var getCurrentPackageFamilyName = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCurrentPackageFamilyName")

// StorePackage returns the MSIX package family name of a Microsoft Store
// install, or "" for other builds.
func StorePackage() (string, error) {
	var length uint32
	result, _, _ := getCurrentPackageFamilyName.Call(uintptr(unsafe.Pointer(&length)), 0)
	switch status := windows.Errno(result); status {
	case appmodelErrorNoPackage:
		return "", nil
	case windows.ERROR_INSUFFICIENT_BUFFER:
	default:
		return "", fmt.Errorf("read package identity: %w", status)
	}
	name := make([]uint16, length)
	result, _, _ = getCurrentPackageFamilyName.Call(
		uintptr(unsafe.Pointer(&length)),
		uintptr(unsafe.Pointer(&name[0])),
	)
	if result != 0 {
		return "", fmt.Errorf("read package identity: %w", windows.Errno(result))
	}
	return windows.UTF16ToString(name), nil
}

// storeProfileDirectory is the Store package's own data folder. Windows
// redirects a package's new files elsewhere under AppData while still editing
// existing ones in place, which would split SQLite from its journal if the
// Store build opened the Setup build's profile.
func storeProfileDirectory() (string, error) {
	family, err := StorePackage()
	if family == "" || err != nil {
		return "", err
	}
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Packages", family, "LocalState"), nil
}

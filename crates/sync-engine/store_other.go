//go:build !windows

package syncengine

// StorePackage returns "": only Windows has Microsoft Store packages.
func StorePackage() (string, error) { return "", nil }

func storeProfileDirectory() (string, error) { return "", nil }

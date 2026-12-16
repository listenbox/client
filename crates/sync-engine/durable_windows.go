package syncengine

import "os"

// FlushFileBuffers requires a handle with write access, so a read-only handle
// fails with "Access is denied".
func durableSync(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	err = file.Sync()
	file.Close()
	return err
}

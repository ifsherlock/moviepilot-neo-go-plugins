package jobqueue

// Windows os.File.Sync flushes file contents; directory handles opened by os.Open
// do not support Sync. os.Rename performs replacement on this platform.
func syncDirectory(string) error { return nil }

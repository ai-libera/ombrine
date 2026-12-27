package mediahelper

// IOSVideoInstalled reports registration without probing the Swift shell
// before its transport is ready.
func IOSVideoInstalled() bool {
	mu.Lock()
	defer mu.Unlock()
	return client != nil
}

package provider

// store writes a complete test fixture. Product updates hold providersMu
// from before their read, not just for the write.
func store(f file) error {
	if err := providersMu.Take(); err != nil {
		return err
	}
	defer providersMu.Unlock()
	return storeLocked(f)
}

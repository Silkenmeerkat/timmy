package clean

// Test files may seed fakes with mutating calls; the scanner ignores them.
func seed(c interface{ DeleteBucket(string) }) { c.DeleteBucket("x") }

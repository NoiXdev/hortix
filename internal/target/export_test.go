package target

// SetPartSize lets tests force small multipart parts.
func SetPartSize(t Target, n uint64) { t.(*s3Target).partSize = n }

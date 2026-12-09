package rules

// Upload is a file sent in a multipart form, as a field's value: what Laravel's
// validator sees as an UploadedFile. `file` takes it, `min` and `max` measure it in
// kilobytes, and a rule about text does not take it.
type Upload struct {
	// Name is the name the browser gave the file.
	Name    string
	Content []byte
}

// Size is the file's size in bytes.
func (u *Upload) Size() int64 { return int64(len(u.Content)) }

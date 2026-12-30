package ide

// Read never fails, and broken parts are in Broken.
func Read(path, text string) *File {
	return &File{
		Path: path, Text: text, Lang: Rattle,
		Items: nil, Uses: nil, Holes: nil, Broken: nil,
	}
}

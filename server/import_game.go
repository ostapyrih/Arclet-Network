package main

// Import formats prepare data, not executable modules. The server chooses the
// validated format from the payload, never the filename or a client-supplied ID.
type importedGame struct {
	id, title, format, runtime string
}

type importFormat struct {
	magic, format, runtime string
	parse                  func([]byte) (id, title string)
}

const (
	javaImportFormat  = "j2p"
	javaImportRuntime = "j2me"
)

var importFormats = [...]importFormat{
	{"J2PK", javaImportFormat, javaImportRuntime, func(p []byte) (string, string) {
		id := suite(p)
		if id == "" {
			return "", ""
		}
		return id, suiteTitle(p)
	}},
}

func inspectImportPackage(p []byte) (importedGame, bool) {
	if len(p) < 4 {
		return importedGame{}, false
	}
	for _, entry := range importFormats {
		if string(p[:4]) != entry.magic {
			continue
		}
		id, title := entry.parse(p)
		if id == "" {
			return importedGame{}, false
		}
		return importedGame{id, title, entry.format, entry.runtime}, true
	}
	return importedGame{}, false
}

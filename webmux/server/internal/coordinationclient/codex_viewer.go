package coordinationclient

// CodexViewerSelection is the current conversation observed on one private
// Codex TUI connection. An empty observation invalidates the previous one.
type CodexViewerSelection struct {
	ThreadID string
	Path     string
}

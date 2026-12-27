package server

import "net/http"

// Quit is closed when the main organiser asked to stop Lanhalla.
func (a *App) Quit() <-chan struct{} { return a.quit }

// quitNow stops the whole program. It first waits for a backup or a restore
// that is still busy.
func (a *App) quitNow(w http.ResponseWriter, r *http.Request) error {
	var in struct{}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	a.backups.mu.Lock()
	defer a.backups.mu.Unlock()
	a.quitOnce.Do(func() { close(a.quit) })
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

package service

import (
	"net/http"

	"github.com/evcc-io/evcc/backup"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/server/service"
)

func init() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /folders", getBackupFolders)

	service.Register("backup", mux)
}

// getBackupFolders suggests folders on mounted drives for the automatic backup
func getBackupFolders(w http.ResponseWriter, req *http.Request) {
	res := make([]service.Option, 0)
	for _, path := range backup.Locations(db.FilePath()) {
		res = append(res, service.Option{Value: path})
	}

	jsonWrite(w, res)
}

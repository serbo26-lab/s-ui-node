package api

import (
	"mime/multipart"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/nodes"
)

func importNodeDB(file multipart.File) ([]string, error) {
	resume := nodes.SuspendControlConnections()
	defer resume()
	return database.ImportDB(file)
}

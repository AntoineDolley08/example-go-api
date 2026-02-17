// =============================================================================
// [8/21] HEALTHCHECK — Le handler le plus simple (bon premier handler a lire)
// Appele par : router (GET /v1/healthcheck) [routes.go]
// Appelle : helpers.go (writeJSON)
// =============================================================================
// Endpoint de sante qui retourne le statut du serveur et sa version.
// Illustre le pattern de base : construire un envelope{} et appeler writeJSON().

package main

import (
	"net/http"
)

func (app *application) healthcheckHandler(w http.ResponseWriter, r *http.Request) {
	env := envelope{
		"status": "available",
		"system_info": map[string]string{
			"environment": app.config.env,
			"version":     version,
		},
	}
	err := app.writeJSON(w, http.StatusOK, env, nil)
	if err != nil {
		app.serverErrorResponse(w, r, err)
	}
}

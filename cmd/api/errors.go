// =============================================================================
// [7/21] ERREURS — Reponses d'erreur HTTP centralisees
// Appele par : tous les handlers et middlewares
// Appelle : helpers.go (writeJSON), internal/jsonlog (PrintError)
// =============================================================================
// Toutes les erreurs HTTP passent par errorResponse() qui les formate en JSON.
// Chaque helper (notFoundResponse, serverErrorResponse, etc.) wrappe errorResponse
// avec un status code HTTP et un message specifique.
//
// PRINCIPE : logError() enregistre le detail technique (pour le dev),
// errorResponse() envoie un message generique au client (pas de fuite d'info).

package main

import (
	"fmt"
	"net/http"
)

// Separation LOGGING vs REPONSE CLIENT : logError enregistre le detail technique
// (pour le developpeur), tandis qu'errorResponse envoie un message generique au
// client. Principe de securite : ne jamais exposer les details internes.
func (app *application) logError(r *http.Request, err error) {
	app.logger.PrintError(err, map[string]string{
		"request_method": r.Method,
		"request_url":    r.URL.String(),
	})
}

// interface{} (ou "any" en Go moderne) accepte N'IMPORTE QUEL type pour message :
// string, map[string]string, struct, etc. Le marshaler JSON saura encoder chaque type.
// Cela permet a failedValidationResponse de passer une map d'erreurs par champ,
// tandis que notFoundResponse passe un simple string.
func (app *application) errorResponse(w http.ResponseWriter, r *http.Request, status int, message interface{}) {
	env := envelope{"error": message}
	// Graceful degradation : si writeJSON echoue, on envoie un status 500 brut
	// sans body. Mieux qu'un crash ou une reponse corrompue.
	err := app.writeJSON(w, status, env, nil)
	if err != nil {
		app.logError(r, err)
		w.WriteHeader(500)
	}
}

// Toutes les fonctions ci-dessous suivent le meme pattern : elles wrappent
// errorResponse() avec un status code HTTP specifique et un message adapte.
// Cette centralisation evite la duplication de code dans les handlers.
// Chaque methode recoit (app *application) : c'est la facon Go de faire
// de l'injection de dependances (acceder au logger via app.logger).

func (app *application) serverErrorResponse(w http.ResponseWriter, r *http.Request, err error) {
	app.logError(r, err)
	message := "the server encountered a problem and could not process your request"
	app.errorResponse(w, r, http.StatusInternalServerError, message)
}

func (app *application) notFoundResponse(w http.ResponseWriter, r *http.Request) {
	message := "the requested resource could not be found"
	app.errorResponse(w, r, http.StatusNotFound, message)
}

func (app *application) methodNotAllowedResponse(w http.ResponseWriter, r *http.Request) {
	message := fmt.Sprintf("the %s method is not supported for this resource", r.Method)
	app.errorResponse(w, r, http.StatusMethodNotAllowed, message)
}

func (app *application) badRequestResponse(w http.ResponseWriter, r *http.Request, err error) {
	app.errorResponse(w, r, http.StatusBadRequest, err.Error())
}

// failedValidationResponse envoie 422 avec une MAP d'erreurs par champ :
// {"error": {"title": "must be provided", "year": "must be greater than 1888"}}
// C'est possible grace au type interface{} de message dans errorResponse.
func (app *application) failedValidationResponse(w http.ResponseWriter, r *http.Request, errors map[string]string) {
	app.errorResponse(w, r, http.StatusUnprocessableEntity, errors)
}

// 409 Conflict : utilise quand l'optimistic locking detecte une modification concurrente.
func (app *application) editConflictResponse(w http.ResponseWriter, r *http.Request) {
	message := "unable to update the record due to an edit conflict, please try again"
	app.errorResponse(w, r, http.StatusConflict, message)
}

func (app *application) rateLimitExceededResponse(w http.ResponseWriter, r *http.Request) {
	message := "rate limit exceeded"
	app.errorResponse(w, r, http.StatusTooManyRequests, message)
}

func (app *application) invalidCredentialsResponse(w http.ResponseWriter, r *http.Request) {
	message := "invalid authentication credentials"
	app.errorResponse(w, r, http.StatusUnauthorized, message)
}

// WWW-Authenticate: Bearer indique au client quel schema d'auth utiliser.
// Les clients HTTP (navigateurs, librairies) interpretent ce header pour
// savoir comment s'authentifier lors de la prochaine requete.
func (app *application) invalidAuthenticationTokenResponse(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	message := "invalid or missing authentication token"
	app.errorResponse(w, r, http.StatusUnauthorized, message)
}

func (app *application) authenticationRequiredResponse(w http.ResponseWriter, r *http.Request) {
	message := "you must be authenticated to access this resource"
	app.errorResponse(w, r, http.StatusUnauthorized, message)
}

// 401 vs 403 : 401 = "qui es-tu ?" (pas authentifie), 403 = "je sais qui tu es
// mais tu n'as pas le droit" (authentifie mais pas autorise).
func (app *application) inactiveAccountResponse(w http.ResponseWriter, r *http.Request) {
	message := "your user account must be activated to access this resource"
	app.errorResponse(w, r, http.StatusForbidden, message)
}

func (app *application) notPermittedResponse(w http.ResponseWriter, r *http.Request) {
	message := "your user account doesn't have the necessary permissions to access this resource"
	app.errorResponse(w, r, http.StatusForbidden, message)
}

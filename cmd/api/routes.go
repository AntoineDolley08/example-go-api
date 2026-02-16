package main

import (
	"expvar"
	"net/http"

	"github.com/julienschmidt/httprouter"
)

func (app *application) routes() http.Handler {
	// httprouter est un routeur HTTP haute performance base sur un TRIE (arbre prefixe).
	// Plus rapide que le http.ServeMux standard de Go pour les routes parametrees.
	router := httprouter.New()

	// Handlers custom pour 404 et 405 : retourne du JSON au lieu du HTML par defaut.
	router.NotFound = http.HandlerFunc(app.notFoundResponse)
	router.MethodNotAllowed = http.HandlerFunc(app.methodNotAllowedResponse)

	// Routes PUBLIQUES (pas de middleware d'auth) :
	router.HandlerFunc(http.MethodGet, "/v1/healthcheck", app.healthcheckHandler)

	// Routes PROTEGEES par permissions :
	// requirePermission("movies:read", handler) cree une chaine :
	//   requirePermission → requireActivatedUser → requireAuthenticatedUser → handler
	// Si l'utilisateur n'a pas la permission, la chaine s'arrete avec un 403.
	router.HandlerFunc(http.MethodGet, "/v1/movies", app.requirePermission("movies:read", app.listMoviesHandler))
	router.HandlerFunc(http.MethodPost, "/v1/movies", app.requirePermission("movies:write", app.createMovieHandler))
	router.HandlerFunc(http.MethodGet, "/v1/movies/:id", app.requirePermission("movies:read", app.showMovieHandler))
	router.HandlerFunc(http.MethodPatch, "/v1/movies/:id", app.requirePermission("movies:write", app.updateMovieHandler))
	router.HandlerFunc(http.MethodDelete, "/v1/movies/:id", app.requirePermission("movies:write", app.deleteMovieHandler))

	// Routes d'authentification (publiques par necessite) :
	router.HandlerFunc(http.MethodPost, "/v1/users", app.registerUserHandler)
	router.HandlerFunc(http.MethodPut, "/v1/users/activated", app.activateUserHandler)
	router.HandlerFunc(http.MethodPut, "/v1/users/password", app.updateUserPasswordHandler)
	router.HandlerFunc(http.MethodPost, "/v1/tokens/authentication", app.createAuthenticationTokenHandler)
	router.HandlerFunc(http.MethodPost, "/v1/tokens/activation", app.createActivationTokenHandler)
	router.HandlerFunc(http.MethodPost, "/v1/tokens/password-reset", app.createPasswordResetTokenHandler)

	// Endpoint de metriques pour le monitoring.
	router.Handler(http.MethodGet, "/debug/vars", expvar.Handler())

	// CHAINE DE MIDDLEWARES : l'ordre d'ecriture est INVERSE de l'ordre d'execution.
	// La requete traverse : metrics → recoverPanic → enableCORS → rateLimit → authenticate → router
	// metrics wrappe tout, donc il mesure le temps total (y compris les autres middlewares).
	// recoverPanic est tot dans la chaine pour capturer les panics de tous les handlers.
	// authenticate est le dernier car il a besoin que CORS et rateLimit soient deja passes.
	return app.metrics(app.recoverPanic(app.enableCORS(app.rateLimit(app.authenticate(router)))))
}

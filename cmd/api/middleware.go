// =============================================================================
// [5/21] MIDDLEWARES — Pre/post-traitement de chaque requete HTTP
// Appele par : app.routes() [routes.go]
// Appelle : context.go (contextSetUser/GetUser), errors.go (reponses d'erreur),
//           internal/data (Users.Get, Permissions.GetAllForUser)
// =============================================================================
// 7 middlewares qui s'executent dans cet ordre pour chaque requete :
//
//   1. metrics()                  — compteurs et duree (expvar + httpsnoop)
//   2. recoverPanic()             — defer/recover, transforme panic en 500
//   3. enableCORS()               — headers CORS + preflight OPTIONS
//   4. rateLimit()                — token bucket per-IP avec mutex
//   5. authenticate()             — JWT HMAC-SHA256 → user dans le contexte
//
// + 3 guards sur les routes protegees :
//   6. requireAuthenticatedUser() — rejette les anonymes (401)
//   7. requireActivatedUser()     — rejette les comptes non actives (403)
//   8. requirePermission()        — verifie permission specifique (403)

package main

import (
	"errors"
	"expvar"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"example-api-go.antoinedolley/internal/data"
	"github.com/felixge/httpsnoop"
	"github.com/pascaldekloe/jwt"
	"golang.org/x/time/rate"
)

// PATTERN MIDDLEWARE en Go : une fonction qui recoit un http.Handler et retourne
// un http.Handler. Le code "avant" next.ServeHTTP = pre-processing,
// le code "apres" (ou dans defer) = post-processing.
//
// recoverPanic attrape les panics pour les convertir en reponse HTTP 500.
// defer + recover() est le seul moyen en Go de recuperer d'un panic.
func (app *application) recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// defer s'execute TOUJOURS, meme apres un panic.
		// Go "deroule" (unwind) la stack lors d'un panic, et execute les defer.
		defer func() {
			// recover() retourne la valeur du panic, ou nil s'il n'y en a pas eu.
			if err := recover(); err != nil {
				// "Connection: close" indique au serveur HTTP de fermer la connexion
				// apres la reponse. Necessaire car l'etat de la connexion est
				// potentiellement corrompu apres un panic.
				w.Header().Set("Connection", "close")
				app.serverErrorResponse(w, r, fmt.Errorf("%s", err))
			}
		}()

		next.ServeHTTP(w, r)
	})
}

// RATE LIMITING per-IP avec l'algorithme TOKEN BUCKET.
// Chaque IP a un "seau" de tokens. Chaque requete consomme 1 token.
// Les tokens se regenerent a rate de cfg.limiter.rps par seconde.
// cfg.limiter.burst = capacite max du seau (requetes en rafale autorisees).
func (app *application) rateLimit(next http.Handler) http.Handler {
	// Struct defini DANS la fonction (pas au niveau du package).
	// Encapsulation : ce type n'est utilise que par ce middleware.
	type client struct {
		limiter  *rate.Limiter
		lastSeen time.Time
	}

	var (
		// sync.Mutex protege l'acces concurrent a la map clients.
		// OBLIGATOIRE car plusieurs goroutines (requetes HTTP) accedent a cette
		// map simultanement. Sans mutex → race condition → crash.
		mu      sync.Mutex
		clients = make(map[string]*client)
	)

	// Goroutine de NETTOYAGE : tourne indefiniment en arriere-plan.
	// Supprime les clients inactifs depuis > 3 minutes pour eviter les fuites memoire.
	// Le mutex garantit que le nettoyage ne se fait pas pendant qu'un handler
	// lit/ecrit dans la map.
	go func() {
		for {
			time.Sleep(time.Minute)
			mu.Lock()
			for ip, client := range clients {
				if time.Since(client.lastSeen) > 3*time.Minute {
					delete(clients, ip)
				}
			}
			mu.Unlock()
		}
	}()

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if app.config.limiter.enabled {
			ip, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil {
				app.serverErrorResponse(w, r, err)
				return
			}

			// Pattern MUTEX : Lock → operations sur la map → Unlock.
			// On n'utilise PAS defer ici car on veut Unlock AVANT l'appel a next.
			// Avec defer, le mutex resterait locke pendant toute la requete.
			mu.Lock()

			if _, found := clients[ip]; !found {
				// rate.NewLimiter(rps, burst) cree un token bucket :
				// - rps tokens ajoutes par seconde
				// - burst = capacite max du seau
				clients[ip] = &client{
					limiter: rate.NewLimiter(rate.Limit(app.config.limiter.rps), app.config.limiter.burst),
				}
			}

			clients[ip].lastSeen = time.Now()

			// Allow() consomme 1 token. Si le seau est vide → false → 429 Too Many Requests.
			if !clients[ip].limiter.Allow() {
				mu.Unlock()
				app.rateLimitExceededResponse(w, r)
				return
			}

			mu.Unlock()
		}

		next.ServeHTTP(w, r)
	})
}

// authenticate extrait l'utilisateur du JWT et le place dans le contexte de la requete.
// Ce middleware s'execute sur TOUTES les requetes (meme sans auth).
func (app *application) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Vary: Authorization indique aux caches (CDN, proxy) que la reponse
		// VARIE selon le header Authorization. Deux requetes avec des tokens
		// differents ne doivent pas recevoir la meme reponse cachee.
		w.Header().Add("Vary", "Authorization")

		authorizationHeader := r.Header.Get("Authorization")

		// Pas de header Authorization → utilisateur anonyme.
		// On continue la chaine : les middlewares requireAuthenticated/Permission
		// rejetteront si necessaire.
		if authorizationHeader == "" {
			r = app.contextSetUser(r, data.AnonymousUser)
			next.ServeHTTP(w, r)
			return
		}

		// Format attendu : "Bearer <token>"
		headerParts := strings.Split(authorizationHeader, " ")
		if len(headerParts) != 2 || headerParts[0] != "Bearer" {
			app.invalidAuthenticationTokenResponse(w, r)
			return
		}

		token := headerParts[1]

		// JWT = JSON Web Token : header.payload.signature (3 parties encodees en base64).
		// HMACCheck verifie la SIGNATURE avec notre secret partage.
		// HMAC-SHA256 = algorithme symetrique (meme secret pour signer et verifier).
		// Si le token a ete modifie (tampered), la signature ne correspondra plus → erreur.
		claims, err := jwt.HMACCheck([]byte(token), []byte(app.config.jwt.secret))
		if err != nil {
			app.invalidAuthenticationTokenResponse(w, r)
			return
		}

		// Validation des CLAIMS (metadonnees du token) :
		// - Valid(time.Now()) : verifie que le token n'est pas expire
		// - Issuer : qui a emis le token (notre app)
		// - AcceptAudience : pour qui est le token (notre app aussi)
		// Ces verifications protegent contre la reutilisation de tokens
		// emis par un autre systeme ou expires.
		if !claims.Valid(time.Now()) {
			app.invalidAuthenticationTokenResponse(w, r)
			return
		}

		if claims.Issuer != "greenlight.alexedwards.net" {
			app.invalidAuthenticationTokenResponse(w, r)
			return
		}

		if !claims.AcceptAudience("greenlight.alexedwards.net") {
			app.invalidAuthenticationTokenResponse(w, r)
			return
		}

		// Subject contient l'ID utilisateur (string dans JWT, on le convertit en int64).
		userID, err := strconv.ParseInt(claims.Subject, 10, 64)
		if err != nil {
			app.serverErrorResponse(w, r, err)
			return
		}

		user, err := app.models.Users.Get(userID)
		if err != nil {
			switch {
			case errors.Is(err, data.ErrRecordNotFound):
				app.invalidAuthenticationTokenResponse(w, r)
			default:
				app.serverErrorResponse(w, r, err)
			}
			return
		}

		// L'utilisateur est stocke dans le contexte de la requete.
		// Tous les handlers en aval y accedent via contextGetUser(r).
		r = app.contextSetUser(r, user)
		next.ServeHTTP(w, r)
	})
}

func (app *application) requireAuthenticatedUser(next http.HandlerFunc) http.HandlerFunc {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := app.contextGetUser(r)
		if user.IsAnonymous() {
			app.authenticationRequiredResponse(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// COMPOSITION DE MIDDLEWARES : requireActivatedUser wrappe son handler dans
// requireAuthenticatedUser. Resultat : la chaine de verification est
// authenticated → activated → handler. Si authenticated echoue, activated
// n'est meme pas atteint.
func (app *application) requireActivatedUser(next http.HandlerFunc) http.HandlerFunc {
	fn := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := app.contextGetUser(r)
		if !user.Activated {
			app.inactiveAccountResponse(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})

	return app.requireAuthenticatedUser(fn)
}

// CLOSURE : code est capture dans la closure retournee.
// requirePermission("movies:read", handler) "fixe" la valeur "movies:read"
// dans le handler retourne. A chaque appel, la permission verifiee est toujours
// "movies:read" sans avoir a la re-passer.
// Chaine complete : permission → activated → authenticated → handler.
func (app *application) requirePermission(code string, next http.HandlerFunc) http.HandlerFunc {
	fn := func(w http.ResponseWriter, r *http.Request) {
		user := app.contextGetUser(r)

		permissions, err := app.models.Permissions.GetAllForUser(user.ID)
		if err != nil {
			app.serverErrorResponse(w, r, err)
			return
		}

		if !permissions.Include(code) {
			app.notPermittedResponse(w, r)
			return
		}

		next.ServeHTTP(w, r)
	}

	return app.requireActivatedUser(fn)
}

// CORS (Cross-Origin Resource Sharing) : mecanisme de securite du navigateur.
// Par defaut, le JavaScript d'un site A ne peut PAS faire de requetes vers un site B.
// CORS permet de definir des exceptions (trusted origins).
func (app *application) enableCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Vary: Origin indique aux caches que la reponse varie selon l'origine.
		w.Header().Add("Vary", "Origin")
		w.Header().Add("Vary", "Access-Control-Request-Method")

		origin := r.Header.Get("Origin")

		if origin != "" && len(app.config.cors.trustedOrigins) != 0 {
			for i := range app.config.cors.trustedOrigins {
				if origin == app.config.cors.trustedOrigins[i] {
					w.Header().Set("Access-Control-Allow-Origin", origin)

					// PREFLIGHT REQUEST : le navigateur envoie une requete OPTIONS AVANT
					// la vraie requete pour demander la permission au serveur.
					// Se produit pour PUT, PATCH, DELETE ou headers non-standard.
					// On repond 200 avec les headers autorises et on RETURN immediatement
					// (pas besoin d'appeler le handler reel).
					if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
						w.Header().Set("Access-Control-Allow-Methods", "OPTIONS, PUT, PATCH, DELETE")
						w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
						w.WriteHeader(http.StatusOK)
						return
					}
				}
			}
		}

		next.ServeHTTP(w, r)
	})
}

// metrics mesure les performances de chaque requete pour le monitoring.
func (app *application) metrics(next http.Handler) http.Handler {
	totalRequestsReceived := expvar.NewInt("total_requests_received")
	totalResponsesSent := expvar.NewInt("total_responses_sent")
	totalProcessingTimeMicroseconds := expvar.NewInt("total_processing_time_μs")
	totalResponsesSentByStatus := expvar.NewMap("total_responses_sent_by_status")

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		totalRequestsReceived.Add(1)

		// httpsnoop.CaptureMetrics wrappe next et capture le status code et la duree
		// SANS modifier le comportement du handler. Astuce : il remplace le
		// ResponseWriter par un wrapper qui enregistre les appels a WriteHeader.
		metrics := httpsnoop.CaptureMetrics(next, w, r)

		totalResponsesSent.Add(1)
		totalProcessingTimeMicroseconds.Add(metrics.Duration.Microseconds())
		totalResponsesSentByStatus.Add(strconv.Itoa(metrics.Code), 1)
	})
}

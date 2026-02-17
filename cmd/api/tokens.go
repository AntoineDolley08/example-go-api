// =============================================================================
// [11/21] HANDLERS TOKENS — Authentification JWT et tokens par email
// Appele par : router [routes.go]
// Appelle : helpers.go, errors.go, internal/data/users.go, internal/data/tokens.go,
//           internal/mailer (via app.background), github.com/pascaldekloe/jwt
// =============================================================================
// 3 handlers pour la gestion des tokens :
//   - createAuthenticationTokenHandler  POST /v1/tokens/authentication — login → JWT
//   - createPasswordResetTokenHandler   POST /v1/tokens/password-reset — token par email
//   - createActivationTokenHandler      POST /v1/tokens/activation     — renvoie token
//
// FLOW D'AUTHENTIFICATION :
//   Client envoie email+password → createAuthenticationTokenHandler → JWT signe
//   → Client inclut "Authorization: Bearer <jwt>" dans ses requetes
//   → middleware authenticate() [middleware.go] verifie le JWT a chaque requete

package main

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"example-api-go.antoinedolley/internal/data"
	"example-api-go.antoinedolley/internal/validator"
	"github.com/pascaldekloe/jwt"
)

// FLOW D'AUTHENTIFICATION :
// 1. Le client envoie email + password
// 2. On verifie les credentials en DB
// 3. Si valides, on cree un JWT signe et on le retourne
// 4. Le client inclut ce JWT dans le header Authorization de ses requetes futures
func (app *application) createAuthenticationTokenHandler(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}

	err := app.readJSON(w, r, &input)
	if err != nil {
		app.badRequestResponse(w, r, err)
		return
	}

	v := validator.New()

	data.ValidateEmail(v, input.Email)
	data.ValidatePasswordPlaintext(v, input.Password)

	if !v.Valid() {
		app.failedValidationResponse(w, r, v.Errors)
		return
	}

	user, err := app.models.Users.GetByEmail(input.Email)
	if err != nil {
		switch {
		// Meme message pour "email inexistant" et "mauvais password" → securite.
		// Un attaquant ne peut pas deviner quels emails sont enregistres.
		case errors.Is(err, data.ErrRecordNotFound):
			app.invalidCredentialsResponse(w, r)
		default:
			app.serverErrorResponse(w, r, err)
		}
		return
	}

	match, err := user.Password.Matches(input.Password)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	if !match {
		app.invalidCredentialsResponse(w, r)
		return
	}

	// CONSTRUCTION DU JWT (JSON Web Token) :
	// Un JWT est compose de 3 parties : header.payload.signature
	// Les CLAIMS sont le payload — les metadonnees du token.
	var claims jwt.Claims
	claims.Subject = strconv.FormatInt(user.ID, 10) // L'ID user en string
	claims.Issued = jwt.NewNumericTime(time.Now())
	claims.NotBefore = jwt.NewNumericTime(time.Now()) // Pas valide avant maintenant
	claims.Expires = jwt.NewNumericTime(time.Now().Add(24 * time.Hour))
	claims.Issuer = "greenlight.alexedwards.net"          // Qui a emis le token
	claims.Audiences = []string{"greenlight.alexedwards.net"} // Pour qui est le token

	// HMACSign signe les claims avec HMAC-SHA256.
	// HMAC = Hash-based Message Authentication Code : garantit que le token
	// n'a pas ete modifie. Seul quelqu'un avec le secret peut creer/verifier la signature.
	// Algorithme SYMETRIQUE : le meme secret est utilise pour signer ET verifier.
	jwtBytes, err := claims.HMACSign(jwt.HS256, []byte(app.config.jwt.secret))
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	err = app.writeJSON(w, http.StatusCreated, envelope{"authentication_token": string(jwtBytes)}, nil)
	if err != nil {
		app.serverErrorResponse(w, r, err)
	}
}

func (app *application) createPasswordResetTokenHandler(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Email string `json:"email"`
	}

	err := app.readJSON(w, r, &input)
	if err != nil {
		app.badRequestResponse(w, r, err)
		return
	}

	v := validator.New()

	if data.ValidateEmail(v, input.Email); !v.Valid() {
		app.failedValidationResponse(w, r, v.Errors)
		return
	}

	user, err := app.models.Users.GetByEmail(input.Email)
	if err != nil {
		switch {
		case errors.Is(err, data.ErrRecordNotFound):
			v.AddError("email", "no matching email address found")
			app.failedValidationResponse(w, r, v.Errors)
		default:
			app.serverErrorResponse(w, r, err)
		}
		return
	}

	if !user.Activated {
		v.AddError("email", "user account must be activated")
		app.failedValidationResponse(w, r, v.Errors)
		return

	}

	// Token de reset : 45 minutes seulement (plus court que l'activation car
	// un lien de reset password est plus sensible — si intercepte, acces total).
	token, err := app.models.Tokens.New(user.ID, 45*time.Minute, data.ScopePasswordReset)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	app.background(func() {
		data := map[string]interface{}{
			"passwordResetToken": token.Plaintext,
		}

		// On utilise user.Email (de la DB) et NON input.Email (du client).
		// Les adresses email peuvent etre case-sensitive selon le serveur mail,
		// donc on utilise la version "officielle" stockee en DB.
		err = app.mailer.Send(user.Email, "token_password_reset.tmpl", data)
		if err != nil {
			app.logger.PrintError(err, nil)
		}
	})

	env := envelope{"message": "an email will be sent to you containing password reset instructions"}

	err = app.writeJSON(w, http.StatusAccepted, env, nil)
	if err != nil {
		app.serverErrorResponse(w, r, err)
	}
}

func (app *application) createActivationTokenHandler(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Email string `json:"email"`
	}

	err := app.readJSON(w, r, &input)
	if err != nil {
		app.badRequestResponse(w, r, err)
		return
	}

	v := validator.New()

	if data.ValidateEmail(v, input.Email); !v.Valid() {
		app.failedValidationResponse(w, r, v.Errors)
		return
	}

	user, err := app.models.Users.GetByEmail(input.Email)
	if err != nil {
		switch {
		case errors.Is(err, data.ErrRecordNotFound):
			v.AddError("email", "no matching email address found")
			app.failedValidationResponse(w, r, v.Errors)
		default:
			app.serverErrorResponse(w, r, err)
		}
		return
	}

	if user.Activated {
		v.AddError("email", "user has already been activated")
		app.failedValidationResponse(w, r, v.Errors)
		return
	}

	token, err := app.models.Tokens.New(user.ID, 3*24*time.Hour, data.ScopeActivation)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	app.background(func() {
		data := map[string]interface{}{
			"activationToken": token.Plaintext,
		}

		err = app.mailer.Send(user.Email, "token_activation.tmpl", data)
		if err != nil {
			app.logger.PrintError(err, nil)
		}
	})

	env := envelope{"message": "an email will be sent to you containing activation instructions"}

	err = app.writeJSON(w, http.StatusAccepted, env, nil)
	if err != nil {
		app.serverErrorResponse(w, r, err)
	}
}

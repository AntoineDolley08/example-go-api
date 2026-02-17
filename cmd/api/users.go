// =============================================================================
// [10/21] HANDLERS UTILISATEURS — Inscription, activation, reset password
// Appele par : router [routes.go]
// Appelle : helpers.go, errors.go, internal/data/users.go, internal/data/tokens.go,
//           internal/mailer (via app.background)
// =============================================================================
// 3 handlers pour le cycle de vie des utilisateurs :
//   - registerUserHandler        POST /v1/users            — inscription + email
//   - activateUserHandler        PUT  /v1/users/activated   — activer via token
//   - updateUserPasswordHandler  PUT  /v1/users/password    — reset password via token
//
// FLOW D'INSCRIPTION :
//   registerUserHandler → cree user (activated=false) → genere token → envoie email
//   → L'utilisateur recoit l'email avec le token
//   → activateUserHandler → verifie token → passe activated=true → supprime tokens

package main

import (
	"errors"
	"net/http"
	"time"

	"example-api-go.antoinedolley/internal/data"
	"example-api-go.antoinedolley/internal/validator"
)

func (app *application) registerUserHandler(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name     string `json:"name"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}

	err := app.readJSON(w, r, &input)
	if err != nil {
		app.badRequestResponse(w, r, err)
		return
	}

	// Activated: false → le user doit confirmer son email avant de pouvoir acceder
	// aux routes protegees (requireActivatedUser rejettera sinon).
	user := &data.User{
		Name:      input.Name,
		Email:     input.Email,
		Activated: false,
	}

	// Password.Set() hash le password avec bcrypt et stocke le hash dans le struct.
	err = user.Password.Set(input.Password)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	v := validator.New()

	if data.ValidateUser(v, user); !v.Valid() {
		app.failedValidationResponse(w, r, v.Errors)
		return
	}

	err = app.models.Users.Insert(user)
	if err != nil {
		switch {
		case errors.Is(err, data.ErrDuplicateEmail):
			v.AddError("email", "a user with this email address already exists")
			app.failedValidationResponse(w, r, v.Errors)
		default:
			app.serverErrorResponse(w, r, err)
		}
		return
	}

	// Permission par defaut : le nouvel utilisateur peut lire les films.
	// "movies:write" devra etre ajoute manuellement (par un admin).
	err = app.models.Permissions.AddForUser(user.ID, "movies:read")
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	// Token d'activation : 3 jours de validite.
	// Envoye par email, le user doit le soumettre a PUT /v1/users/activated.
	token, err := app.models.Tokens.New(user.ID, 3*24*time.Hour, data.ScopeActivation)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	// BACKGROUND JOB : l'envoi d'email se fait dans une goroutine separee.
	// L'utilisateur recoit la reponse HTTP immediatement sans attendre l'email.
	// app.background() track la goroutine avec WaitGroup pour le graceful shutdown.
	// Si l'email echoue, on log l'erreur mais on ne renvoie PAS d'erreur au client
	// (le user est deja cree en DB, on ne peut pas "annuler").
	app.background(func() {
		data := map[string]interface{}{
			"activationToken": token.Plaintext,
			"userID":          user.ID,
		}

		err = app.mailer.Send(user.Email, "user_welcome.tmpl", data)
		if err != nil {
			app.logger.PrintError(err, nil)
		}
	})

	// 202 Accepted (pas 201 Created) : indique que la requete a ete acceptee
	// mais le traitement n'est pas entierement termine (email en cours d'envoi).
	err = app.writeJSON(w, http.StatusAccepted, envelope{"user": user}, nil)
	if err != nil {
		app.serverErrorResponse(w, r, err)
	}
}

// FLOW D'ACTIVATION :
// 1. registerUserHandler cree le user (activated=false) + genere token
// 2. Le user recoit le token par email
// 3. Le user soumet le token ici
// 4. On verifie le token, on active le user, on supprime les tokens d'activation
func (app *application) activateUserHandler(w http.ResponseWriter, r *http.Request) {
	var input struct {
		TokenPlaintext string `json:"token"`
	}

	err := app.readJSON(w, r, &input)
	if err != nil {
		app.badRequestResponse(w, r, err)
		return
	}

	v := validator.New()

	if data.ValidateTokenPlaintext(v, input.TokenPlaintext); !v.Valid() {
		app.failedValidationResponse(w, r, v.Errors)
		return
	}

	// GetForToken hash le token recu, puis le compare au hash en DB.
	// Retrouve le user associe si le token est valide et non expire.
	user, err := app.models.Users.GetForToken(data.ScopeActivation, input.TokenPlaintext)
	if err != nil {
		switch {
		case errors.Is(err, data.ErrRecordNotFound):
			v.AddError("token", "invalid or expired activation token")
			app.failedValidationResponse(w, r, v.Errors)
		default:
			app.serverErrorResponse(w, r, err)
		}
		return
	}

	user.Activated = true

	err = app.models.Users.Update(user)
	if err != nil {
		switch {
		case errors.Is(err, data.ErrEditConflict):
			app.editConflictResponse(w, r)
		default:
			app.serverErrorResponse(w, r, err)
		}
		return
	}

	// Supprime TOUS les tokens d'activation pour ce user.
	// Securite : empeche la reutilisation du token apres activation.
	err = app.models.Tokens.DeleteAllForUser(data.ScopeActivation, user.ID)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	err = app.writeJSON(w, http.StatusOK, envelope{"user": user}, nil)
	if err != nil {
		app.serverErrorResponse(w, r, err)
	}
}

// FLOW DE RESET PASSWORD :
// 1. createPasswordResetTokenHandler genere un token (45 min) et l'envoie par email
// 2. Le user soumet le token + nouveau password ici
// 3. On verifie le token, on change le password, on supprime les tokens de reset
func (app *application) updateUserPasswordHandler(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Password       string `json:"password"`
		TokenPlaintext string `json:"token"`
	}

	err := app.readJSON(w, r, &input)
	if err != nil {
		app.badRequestResponse(w, r, err)
		return
	}

	v := validator.New()

	data.ValidatePasswordPlaintext(v, input.Password)
	data.ValidateTokenPlaintext(v, input.TokenPlaintext)

	if !v.Valid() {
		app.failedValidationResponse(w, r, v.Errors)
		return
	}

	user, err := app.models.Users.GetForToken(data.ScopePasswordReset, input.TokenPlaintext)
	if err != nil {
		switch {
		case errors.Is(err, data.ErrRecordNotFound):
			v.AddError("token", "invalid or expired password reset token")
			app.failedValidationResponse(w, r, v.Errors)
		default:
			app.serverErrorResponse(w, r, err)
		}
		return
	}

	err = user.Password.Set(input.Password)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	err = app.models.Users.Update(user)
	if err != nil {
		switch {
		case errors.Is(err, data.ErrEditConflict):
			app.editConflictResponse(w, r)
		default:
			app.serverErrorResponse(w, r, err)
		}
		return
	}

	err = app.models.Tokens.DeleteAllForUser(data.ScopePasswordReset, user.ID)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	env := envelope{"message": "your password was successfully reset"}

	err = app.writeJSON(w, http.StatusOK, env, nil)
	if err != nil {
		app.serverErrorResponse(w, r, err)
	}
}

// =============================================================================
// [9/21] HANDLERS FILMS — CRUD complet sur les films
// Appele par : router [routes.go] (apres requirePermission)
// Appelle : helpers.go (readJSON, writeJSON, readIDParam), errors.go,
//           internal/data/movies.go (Insert, Get, Update, Delete, GetAll)
// =============================================================================
// 5 handlers pour les operations CRUD :
//   - createMovieHandler  POST   /v1/movies      — creer un film
//   - showMovieHandler    GET    /v1/movies/:id   — voir un film
//   - updateMovieHandler  PATCH  /v1/movies/:id   — modifier (partial update)
//   - deleteMovieHandler  DELETE /v1/movies/:id   — supprimer un film
//   - listMoviesHandler   GET    /v1/movies       — lister avec filtres et pagination

package main

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"example-api-go.antoinedolley/internal/data"
	"example-api-go.antoinedolley/internal/validator"
)

func (app *application) createMovieHandler(w http.ResponseWriter, r *http.Request) {
	// STRUCT ANONYME pour le parsing du JSON d'entree.
	// On ne reutilise pas data.Movie directement car les champs d'entree
	// peuvent differer du modele (pas d'ID, pas de CreatedAt, etc.).
	var input struct {
		Title   string       `json:"title"`
		Year    int32        `json:"year"`
		Runtime data.Runtime `json:"runtime"`
		Genres  []string     `json:"genres"`
	}

	err := app.readJSON(w, r, &input)
	if err != nil {
		app.badRequestResponse(w, r, err)
		return
	}

	// POINTEUR &data.Movie{} car Insert() va modifier le struct
	// (ajouter ID, CreatedAt, Version generes par la DB).
	movie := &data.Movie{
		Title:   input.Title,
		Year:    input.Year,
		Runtime: input.Runtime,
		Genres:  input.Genres,
	}

	v := validator.New()

	if data.ValidateMovie(v, movie); !v.Valid() {
		app.failedValidationResponse(w, r, v.Errors)
		return
	}

	err = app.models.Movies.Insert(movie)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	// Header Location : standard REST pour indiquer l'URL de la ressource creee.
	// Le client peut faire un GET sur cette URL pour recuperer le film.
	headers := make(http.Header)
	headers.Set("Location", fmt.Sprintf("/v1/movies/%d", movie.ID))

	// 201 Created (pas 200 OK) : indique qu'une nouvelle ressource a ete creee.
	err = app.writeJSON(w, http.StatusCreated, envelope{"movie": movie}, headers)
	if err != nil {
		app.serverErrorResponse(w, r, err)
	}
}

func (app *application) showMovieHandler(w http.ResponseWriter, r *http.Request) {
	id, err := app.readIDParam(r)
	if err != nil {
		app.notFoundResponse(w, r)
		return
	}

	movie, err := app.models.Movies.Get(id)
	if err != nil {
		switch {
		case errors.Is(err, data.ErrRecordNotFound):
			app.notFoundResponse(w, r)
		default:
			app.serverErrorResponse(w, r, err)
		}
		return
	}

	err = app.writeJSON(w, http.StatusOK, envelope{"movie": movie}, nil)
	if err != nil {
		app.serverErrorResponse(w, r, err)
	}
}

func (app *application) updateMovieHandler(w http.ResponseWriter, r *http.Request) {
	id, err := app.readIDParam(r)
	if err != nil {
		app.notFoundResponse(w, r)
		return
	}

	movie, err := app.models.Movies.Get(id)
	if err != nil {
		switch {
		case errors.Is(err, data.ErrRecordNotFound):
			app.notFoundResponse(w, r)
		default:
			app.serverErrorResponse(w, r, err)
		}
		return
	}

	// Header optionnel X-Expected-Version : le client peut specifier la version
	// qu'il s'attend a modifier. Si elle ne correspond pas, c'est un conflit.
	if r.Header.Get("X-Expected-Version") != "" {
		if strconv.FormatInt(int64(movie.Version), 32) != r.Header.Get("X-Expected-Version") {
			app.editConflictResponse(w, r)
			return
		}
	}

	// PARTIAL UPDATE avec POINTEURS pour distinguer "non fourni" vs "valeur zero" :
	// - *string nil → le champ n'etait PAS dans le JSON → on ne modifie pas
	// - *string pointe vers "" → le champ etait dans le JSON avec valeur vide
	// Sans pointeurs, Title "" et "non fourni" seraient indistinguables
	// (les deux seraient la zero value de string).
	// Les slices (Genres) n'ont pas besoin de pointeur : nil slice = absent.
	var input struct {
		Title   *string       `json:"title"`
		Year    *int32        `json:"year"`
		Runtime *data.Runtime `json:"runtime"`
		Genres  []string      `json:"genres"`
	}

	err = app.readJSON(w, r, &input)
	if err != nil {
		app.badRequestResponse(w, r, err)
		return
	}

	// On applique seulement les champs fournis. *input.Title dereference le pointeur
	// pour obtenir la valeur string sous-jacente.
	if input.Title != nil {
		movie.Title = *input.Title
	}

	if input.Year != nil {
		movie.Year = *input.Year
	}

	if input.Runtime != nil {
		movie.Runtime = *input.Runtime
	}

	if input.Genres != nil {
		movie.Genres = input.Genres
	}

	v := validator.New()

	if data.ValidateMovie(v, movie); !v.Valid() {
		app.failedValidationResponse(w, r, v.Errors)
		return
	}

	err = app.models.Movies.Update(movie)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	err = app.models.Movies.Update(movie)
	if err != nil {
		switch {
		case errors.Is(err, data.ErrEditConflict):
			app.editConflictResponse(w, r)
		default:
			app.serverErrorResponse(w, r, err)
		}
		return
	}

	err = app.writeJSON(w, http.StatusOK, envelope{"movie": movie}, nil)
	if err != nil {
		app.serverErrorResponse(w, r, err)
	}
}

func (app *application) deleteMovieHandler(w http.ResponseWriter, r *http.Request) {
	id, err := app.readIDParam(r)
	if err != nil {
		app.notFoundResponse(w, r)
		return
	}

	err = app.models.Movies.Delete(id)
	if err != nil {
		switch {
		case errors.Is(err, data.ErrRecordNotFound):
			app.notFoundResponse(w, r)
		default:
			app.serverErrorResponse(w, r, err)
		}
		return
	}

	err = app.writeJSON(w, http.StatusOK, envelope{"message": "movie successfully deleted"}, nil)
	if err != nil {
		app.serverErrorResponse(w, r, err)
	}
}

func (app *application) listMoviesHandler(w http.ResponseWriter, r *http.Request) {
	// STRUCT EMBEDDING : data.Filters est "integre" dans input.
	// Les champs de Filters (Page, PageSize, Sort, SortSafelist) sont accessibles
	// directement : input.Page au lieu de input.Filters.Page.
	// C'est de la COMPOSITION (pas de l'heritage) : Go n'a pas d'heritage.
	var input struct {
		Title  string
		Genres []string
		data.Filters
	}

	v := validator.New()
	qs := r.URL.Query()

	input.Title = app.readString(qs, "title", "")
	input.Genres = app.readCSV(qs, "genres", []string{})
	input.Filters.Page = app.readInt(qs, "page", 1, v)
	input.Filters.PageSize = app.readInt(qs, "page_size", 20, v)
	input.Filters.Sort = app.readString(qs, "sort", "id")
	input.Filters.SortSafelist = []string{"id", "title", "year", "runtime", "-id", "-title", "-year", "-runtime"}

	if data.ValidateFilters(v, input.Filters); !v.Valid() {
		app.failedValidationResponse(w, r, v.Errors)
		return
	}

	movies, metadata, err := app.models.Movies.GetAll(input.Title, input.Genres, input.Filters)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	err = app.writeJSON(w, http.StatusOK, envelope{"movies": movies, "metadata": metadata}, nil)
	if err != nil {
		app.serverErrorResponse(w, r, err)
	}
}

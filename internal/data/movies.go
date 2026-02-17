// =============================================================================
// [13/21] MODELE FILMS — Acces base de donnees pour les films
// Appele par : handlers films [cmd/api/movies.go]
// Appelle : PostgreSQL via database/sql, internal/validator
// =============================================================================
// Repository pattern : MovieModel encapsule toutes les operations SQL sur la table movies.
// Patterns cles : context timeout, requetes parametrees, optimistic locking, full-text search.

package data

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"example-api-go.antoinedolley/internal/validator"
	"github.com/lib/pq"
)

// Pattern REPOSITORY : MovieModel encapsule le connection pool *sql.DB.
// Toutes les operations DB pour les films passent par cette structure.
// Separation des responsabilites : MovieModel = acces donnees, handlers = logique HTTP.
type MovieModel struct {
	DB *sql.DB
}

type MockMovieModel struct{}

// STRUCT TAGS json:"..." controlent la serialisation JSON :
// - json:"id" → le champ s'appelle "id" en JSON (pas "ID")
// - json:"-" → le champ est EXCLU du JSON (CreatedAt invisible dans les reponses)
// - json:"year,omitempty" → le champ est omis si sa valeur est zero (0, "", nil)
// Ces tags sont lus par reflection lors de json.Marshal() / json.Unmarshal().
type Movie struct {
	ID        int64     `json:"id"`
	CreatedAt time.Time `json:"-"`
	Title     string    `json:"title"`
	Year      int32     `json:"year,omitempty"`
	// Runtime utilise notre type personnalise (voir runtime.go).
	// omitempty fonctionne aussi sur les types custom : si Runtime == 0,
	// le champ est omis et MarshalJSON() n'est meme pas appele.
	Runtime Runtime  `json:"runtime,omitempty"`
	Genres  []string `json:"genres,omitempty"`
	// Version sert a l'OPTIMISTIC LOCKING (voir methode Update ci-dessous).
	Version int32 `json:"version"`
}

func ValidateMovie(v *validator.Validator, movie *Movie) {
	v.Check(movie.Title != "", "title", "must be provided")
	v.Check(len(movie.Title) <= 500, "title", "must not be more than 500 bytes long")
	v.Check(movie.Year != 0, "year", "must be provided")
	v.Check(movie.Year >= 1888, "year", "must be greater than 1888")
	v.Check(movie.Year <= int32(time.Now().Year()), "year", "must not be in the future")
	v.Check(movie.Runtime != 0, "runtime", "must be provided")
	v.Check(movie.Runtime > 0, "runtime", "must be a positive integer")
	v.Check(movie.Genres != nil, "genres", "must be provided")
	v.Check(len(movie.Genres) >= 1, "genres", "must contain at least 1 genre")
	v.Check(len(movie.Genres) <= 5, "genres", "must not contain more than 5 genres")
	v.Check(validator.Unique(movie.Genres), "genres", "must not contain duplicate values")
}

// Insert recoit un POINTEUR *Movie car la DB va generer id, created_at et version
// via RETURNING, et on veut modifier le struct original (pas une copie).
func (m MovieModel) Insert(movie *Movie) error {
	// $1, $2, $3, $4 = REQUETES PARAMETREES : protegent contre les injections SQL.
	// Le driver pq remplace les placeholders par les valeurs de args de facon securisee.
	// RETURNING permet de recuperer les valeurs generees par la DB en une seule requete.
	query := `
INSERT INTO movies (title, year, runtime, genres)
VALUES ($1, $2, $3, $4)
RETURNING id, created_at, version`

	// pq.Array() convertit le slice Go []string en type array PostgreSQL (text[]).
	// PostgreSQL a un type array natif, et le driver pq gere la conversion.
	args := []interface{}{movie.Title, movie.Year, movie.Runtime, pq.Array(movie.Genres)}

	// context.WithTimeout cree un contexte qui EXPIRE apres 3 secondes.
	// Si la requete DB depasse ce delai, elle est annulee automatiquement.
	// Protege contre les requetes qui bloquent indefiniment (DB surchargee, deadlock).
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	// defer cancel() est OBLIGATOIRE : libere les ressources du timer du contexte.
	// Sans ca, le timer continue de tourner en memoire → fuite de ressources.
	defer cancel()

	// args... "decompose" la slice en arguments individuels (comme *args en Python
	// ou ...args en JavaScript). QueryRowContext attend des arguments variadic.
	// .Scan() ecrit les valeurs RETURNING dans les champs du struct via pointeurs (&).
	return m.DB.QueryRowContext(ctx, query, args...).Scan(&movie.ID, &movie.CreatedAt, &movie.Version)
}

func (m MovieModel) Get(id int64) (*Movie, error) {
	if id < 1 {
		return nil, ErrRecordNotFound
	}

	query := `
SELECT id, created_at, title, year, runtime, genres, version
FROM movies
WHERE id = $1`

	var movie Movie

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	err := m.DB.QueryRowContext(ctx, query, id).Scan(
		&movie.ID,
		&movie.CreatedAt,
		&movie.Title,
		&movie.Year,
		&movie.Runtime,
		// pq.Array(&movie.Genres) convertit l'array PostgreSQL en []string Go.
		pq.Array(&movie.Genres),
		&movie.Version,
	)

	if err != nil {
		switch {
		// errors.Is() compare avec une erreur sentinelle en "unwrappant" la chaine d'erreurs.
		// Contrairement a err == sql.ErrNoRows, errors.Is fonctionne meme si l'erreur
		// a ete wrappee avec fmt.Errorf("%w", err). Pattern Go 1.13+.
		case errors.Is(err, sql.ErrNoRows):
			return nil, ErrRecordNotFound
		default:
			return nil, err
		}
	}

	return &movie, nil
}

// OPTIMISTIC LOCKING : au lieu de verrouiller la ligne en DB pendant l'update,
// on verifie que la version n'a pas change entre le GET et l'UPDATE.
// WHERE id = $5 AND version = $6 → si un autre utilisateur a modifie entre-temps,
// la version a change, la clause WHERE ne matche plus, et on recoit sql.ErrNoRows.
// Plus performant qu'un lock pessimiste car pas de blocage en DB.
func (m MovieModel) Update(movie *Movie) error {
	query := `
UPDATE movies
SET title = $1, year = $2, runtime = $3, genres = $4, version = version + 1
WHERE id = $5 AND version = $6
RETURNING version`

	args := []interface{}{
		movie.Title,
		movie.Year,
		movie.Runtime,
		pq.Array(movie.Genres),
		movie.ID,
		movie.Version,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	err := m.DB.QueryRowContext(ctx, query, args...).Scan(&movie.Version)
	if err != nil {
		switch {
		// sql.ErrNoRows ici signifie que la version a change → conflit d'edition.
		case errors.Is(err, sql.ErrNoRows):
			return ErrEditConflict
		default:
			return err
		}
	}

	return nil
}

func (m MovieModel) Delete(id int64) error {
	if id < 1 {
		return ErrRecordNotFound
	}

	query := `
DELETE FROM movies
WHERE id = $1`

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	// ExecContext (pas QueryRowContext) car on ne lit pas de lignes retournees.
	// result contient des metadonnees sur l'operation (nombre de lignes affectees).
	result, err := m.DB.ExecContext(ctx, query, id)
	if err != nil {
		return err
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}

	if rowsAffected == 0 {
		return ErrRecordNotFound
	}

	return nil
}

func (m MovieModel) GetAll(title string, genres []string, filters Filters) ([]*Movie, Metadata, error) {
	// WINDOW FUNCTION count(*) OVER() : calcule le total des resultats filtres SANS
	// requete separee. Une seule requete retourne les lignes paginees + le total.
	// Beaucoup plus efficace que faire SELECT COUNT(*) + SELECT avec LIMIT/OFFSET.
	//
	// to_tsvector/plainto_tsquery : FULL-TEXT SEARCH PostgreSQL.
	// Convertit le titre en vecteur de mots normalises et cherche les correspondances.
	// Plus puissant qu'un LIKE car gere les formes flexionnelles et l'insensibilite accent.
	//
	// genres @> $2 : operateur PostgreSQL "contient". Verifie que genres contient
	// TOUS les elements du tableau $2. Ex: {"action","comedy"} @> {"action"} = true.
	//
	// fmt.Sprintf pour ORDER BY car les requetes parametrees ($1, $2) ne supportent
	// PAS les noms de colonnes dynamiques. sortColumn() utilise une safelist pour
	// prevenir l'injection SQL (voir filters.go).
	query := fmt.Sprintf(`
SELECT count(*) OVER(), id, created_at, title, year, runtime, genres, version
FROM movies
WHERE (to_tsvector('simple', title) @@ plainto_tsquery('simple', $1) OR $1 = '')
AND (genres @> $2 OR $2 = '{}')
ORDER BY %s %s, id ASC
LIMIT $3 OFFSET $4`, filters.sortColumn(), filters.sortDirection())

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	args := []interface{}{title, pq.Array(genres), filters.limit(), filters.offset()}

	// QueryContext (pas QueryRowContext) car on attend PLUSIEURS lignes.
	rows, err := m.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, Metadata{}, err
	}
	// defer rows.Close() est CRITIQUE : libere la connexion DB dans le pool.
	// Sans ca, la connexion reste "occupee" et le pool peut s'epuiser,
	// bloquant toutes les nouvelles requetes. C'est un pattern obligatoire.
	defer rows.Close()

	totalRecords := 0
	movies := []*Movie{}

	// rows.Next() avance au resultat suivant et retourne false quand il n'y en a plus.
	for rows.Next() {
		var movie Movie

		err := rows.Scan(
			&totalRecords,
			&movie.ID,
			&movie.CreatedAt,
			&movie.Title,
			&movie.Year,
			&movie.Runtime,
			pq.Array(&movie.Genres),
			&movie.Version,
		)
		if err != nil {
			return nil, Metadata{}, err
		}

		movies = append(movies, &movie)
	}

	// rows.Err() verifie s'il y a eu une erreur PENDANT l'iteration
	// (ex: connexion perdue). rows.Next() peut retourner false a cause
	// d'une erreur, pas seulement parce qu'il n'y a plus de resultats.
	if err = rows.Err(); err != nil {
		return nil, Metadata{}, err
	}

	metadata := calculateMetadata(totalRecords, filters.Page, filters.PageSize)

	return movies, metadata, nil
}

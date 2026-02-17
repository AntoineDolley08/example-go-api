# Greenlight API

> **Projet realise en suivant le livre [Let's Go Further](https://lets-go-further.alexedwards.net/) d'Alex Edwards.**
> Ce livre est un excellent guide pour apprendre a construire des API REST en Go.
> Tout le code de ce projet est base sur les patterns et l'architecture du livre.

API REST en Go pour gerer un catalogue de films, avec authentification JWT, rate limiting, CORS, et deploiement production.

## Stack technique

- **Go** — langage principal
- **PostgreSQL** — base de donnees (avec full-text search et arrays natifs)
- **JWT (HMAC-SHA256)** — authentification stateless
- **bcrypt** — hashage des mots de passe
- **httprouter** — routeur HTTP performant
- **golang-migrate** — gestion des migrations de schema

## Architecture du projet

```
.
├── cmd/api/              # Point d'entree et couche HTTP
│   ├── main.go           # Bootstrap, config, injection de dependances
│   ├── server.go         # Serveur HTTP avec graceful shutdown
│   ├── routes.go         # Definition des routes et chaine de middlewares
│   ├── middleware.go      # Rate limiting, auth JWT, CORS, metriques
│   ├── helpers.go        # Lecture/ecriture JSON, goroutines background
│   ├── errors.go         # Reponses d'erreur centralisees
│   ├── context.go        # Stockage utilisateur dans le contexte requete
│   ├── healthcheck.go    # Endpoint de sante
│   ├── movies.go         # Handlers CRUD films
│   ├── users.go          # Handlers inscription, activation, reset password
│   └── tokens.go         # Handlers creation JWT et tokens
├── internal/
│   ├── data/             # Modeles et acces base de donnees
│   │   ├── models.go     # Registre des modeles + erreurs sentinelles
│   │   ├── movies.go     # MovieModel (CRUD, full-text search, pagination)
│   │   ├── users.go      # UserModel (bcrypt, optimistic locking)
│   │   ├── tokens.go     # TokenModel (crypto/rand, SHA-256)
│   │   ├── permissions.go # PermissionModel (many-to-many)
│   │   ├── filters.go    # Pagination et tri securise
│   │   └── runtime.go    # Type Runtime avec JSON custom
│   ├── jsonlog/          # Logger structure JSON
│   ├── mailer/           # Envoi d'emails SMTP avec templates embarques
│   └── validator/        # Framework de validation avec accumulation d'erreurs
├── migrations/           # Fichiers de migration SQL
├── remote/production/    # Config deploiement (Caddy, systemd)
├── Makefile              # Commandes de build et developpement
└── go.mod
```

## Pre-requis

- **Go** 1.21+
- **PostgreSQL** 16+ (ou Docker)
- **golang-migrate** — `go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest`
- **direnv** (optionnel) — charge automatiquement les variables d'environnement

## Installation

### 1. Base de donnees avec Docker

```bash
docker run -d \
  --name greenlight_postgres \
  -e POSTGRES_USER=api_user \
  -e POSTGRES_PASSWORD=api_password \
  -e POSTGRES_DB=go_api_db \
  -v pgdata_greenlight:/var/lib/postgresql/data \
  -p 5432:5432 \
  postgres:16-alpine
```

Creer la base et l'utilisateur de l'application :

```bash
docker exec -it greenlight_postgres psql -U api_user -d go_api_db
```

```sql
CREATE DATABASE greenlight;
CREATE ROLE greenlight WITH LOGIN PASSWORD 'pa55word';

-- se connecter a la base greenlight
\c greenlight

-- extensions et permissions
CREATE EXTENSION IF NOT EXISTS citext;
GRANT ALL PRIVILEGES ON DATABASE greenlight TO greenlight;
GRANT ALL ON SCHEMA public TO greenlight;
```

### 2. Variable d'environnement

Creer un fichier `.envrc` a la racine :

```bash
export GREENLIGHT_DB_DSN=postgres://greenlight:pa55word@localhost/greenlight?sslmode=disable
```

Si vous utilisez direnv : `direnv allow`. Sinon : `source .envrc`.

### 3. Migrations

```bash
make db/migrations/up
```

### 4. Lancer le serveur

```bash
make run/api
```

Le serveur demarre sur `http://localhost:4000`.

## Configuration

Tous les parametres sont configurables via des flags CLI :

| Flag | Defaut | Description |
|------|--------|-------------|
| `-port` | `4000` | Port du serveur |
| `-env` | `development` | Environnement (development/staging/production) |
| `-db-dsn` | `""` | DSN PostgreSQL |
| `-db-max-open-conns` | `25` | Connexions max ouvertes dans le pool |
| `-db-max-idle-conns` | `25` | Connexions max inactives dans le pool |
| `-db-max-idle-time` | `15m` | Duree max d'inactivite d'une connexion |
| `-limiter-enabled` | `true` | Activer le rate limiting |
| `-limiter-rps` | `2` | Requetes par seconde (par IP) |
| `-limiter-burst` | `4` | Rafale maximum autorisee |
| `-smtp-host` | `smtp.mailtrap.io` | Serveur SMTP |
| `-smtp-port` | `25` | Port SMTP |
| `-smtp-username` | — | Nom d'utilisateur SMTP |
| `-smtp-password` | — | Mot de passe SMTP |
| `-smtp-sender` | `Greenlight <no-reply@...>` | Adresse d'envoi |
| `-cors-trusted-origins` | — | Origines CORS autorisees (separees par espaces) |
| `-jwt-secret` | `""` | Secret de signature JWT |

Exemple :

```bash
go run ./cmd/api \
  -db-dsn=$GREENLIGHT_DB_DSN \
  -jwt-secret=mon-secret-jwt \
  -cors-trusted-origins="http://localhost:3000 http://localhost:8080"
```

## Endpoints API

### Publics

| Methode | URL | Description |
|---------|-----|-------------|
| `GET` | `/v1/healthcheck` | Statut du serveur |
| `POST` | `/v1/users` | Inscription |
| `PUT` | `/v1/users/activated` | Activation du compte (via token email) |
| `PUT` | `/v1/users/password` | Reset du mot de passe (via token email) |
| `POST` | `/v1/tokens/authentication` | Connexion (retourne un JWT) |
| `POST` | `/v1/tokens/activation` | Renvoyer un token d'activation |
| `POST` | `/v1/tokens/password-reset` | Demander un reset de mot de passe |

### Proteges (JWT + permissions)

| Methode | URL | Permission | Description |
|---------|-----|------------|-------------|
| `GET` | `/v1/movies` | `movies:read` | Lister les films (filtres, pagination, tri) |
| `POST` | `/v1/movies` | `movies:write` | Creer un film |
| `GET` | `/v1/movies/:id` | `movies:read` | Voir un film |
| `PATCH` | `/v1/movies/:id` | `movies:write` | Modifier un film (partiel) |
| `DELETE` | `/v1/movies/:id` | `movies:write` | Supprimer un film |

### Metriques

| Methode | URL | Description |
|---------|-----|-------------|
| `GET` | `/debug/vars` | Metriques runtime (goroutines, DB, requetes) |

## Exemples

### Inscription

```bash
curl -X POST http://localhost:4000/v1/users \
  -H "Content-Type: application/json" \
  -d '{"name": "Alice", "email": "alice@example.com", "password": "pa55word123"}'
```

### Connexion

```bash
curl -X POST http://localhost:4000/v1/tokens/authentication \
  -H "Content-Type: application/json" \
  -d '{"email": "alice@example.com", "password": "pa55word123"}'
```

### Creer un film

```bash
curl -X POST http://localhost:4000/v1/movies \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer <token>" \
  -d '{"title": "Inception", "year": 2010, "runtime": "148 mins", "genres": ["sci-fi", "action"]}'
```

### Lister les films avec filtres

```bash
curl "http://localhost:4000/v1/movies?title=inception&sort=-year&page_size=5" \
  -H "Authorization: Bearer <token>"
```

## Commandes Make

| Commande | Description |
|----------|-------------|
| `make run/api` | Lancer le serveur en mode developpement |
| `make build/api` | Compiler le binaire (avec version et build time) |
| `make audit` | Formater, vet, staticcheck et tests |
| `make vendor` | Vendorer les dependances |
| `make db/psql` | Se connecter a la base avec psql |
| `make db/migrations/new name=xxx` | Creer un nouveau fichier de migration |
| `make db/migrations/up` | Appliquer les migrations |

## Deploiement

Le dossier `remote/production/` contient les fichiers pour un deploiement en production :

- **`Caddyfile`** — reverse proxy Caddy avec TLS automatique (bloque `/debug/*`)
- **`api.service`** — service systemd avec redemarrage automatique

Le binaire est compile avec la version Git et le timestamp de build injectes via `-ldflags`.

## Securite

- Mots de passe hashes avec **bcrypt** (cost 12)
- Tokens d'activation/reset stockes en **SHA-256** en base de donnees
- Rate limiting **per-IP** avec algorithme token bucket
- **CORS** configurable avec whitelist d'origines
- Requetes DB avec **timeout de 3 secondes** via context
- Body HTTP limite a **1 Mo** (protection DoS)
- **Optimistic locking** sur les updates (champ version)

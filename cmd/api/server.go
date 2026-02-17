// =============================================================================
// [2/21] SERVEUR HTTP — Demarrage et arret propre (graceful shutdown)
// Appele par : main() [main.go]
// Appelle : app.routes() [routes.go]
// =============================================================================
// Configure le serveur HTTP avec ses timeouts, lance l'ecoute des requetes,
// et orchestre le GRACEFUL SHUTDOWN via les signaux OS (SIGINT, SIGTERM).
//
// FLUX D'ARRET :
//   Signal OS (Ctrl+C / kill)
//     → srv.Shutdown()   — refuse nouvelles connexions, attend les requetes en cours
//     → app.wg.Wait()    — attend la fin des goroutines background (emails, etc.)
//     → programme termine proprement

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func (app *application) serve() error {
	srv := &http.Server{
		Addr:    fmt.Sprintf(":%d", app.config.port),
		Handler: app.routes(),
		// TIMEOUTS du serveur HTTP — essentiels pour eviter l'epuisement des ressources :
		// IdleTimeout : duree max d'une connexion keep-alive inactive.
		// ReadTimeout : duree max pour lire la requete (headers + body).
		// WriteTimeout : duree max pour ecrire la reponse.
		// Sans ces limites, un client lent/malveillant peut bloquer une connexion indefiniment.
		IdleTimeout:  time.Minute,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	// CHANNEL pour synchroniser la goroutine de shutdown avec le main.
	// Un channel est un "tuyau" pour envoyer des valeurs entre goroutines.
	// make(chan error) cree un channel NON-BUFFERISE : l'envoi bloque
	// jusqu'a ce que quelqu'un lise de l'autre cote (et vice-versa).
	shutdownError := make(chan error)

	// GOROUTINE dediee a l'ecoute des signaux OS.
	go func() {
		// Channel buffered (taille 1) pour les signaux OS.
		// SIGINT = Ctrl+C, SIGTERM = kill (commande par defaut de systemd).
		// signal.Notify enregistre notre channel pour recevoir ces signaux.
		quit := make(chan os.Signal, 1)
		signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

		// s := <-quit BLOQUE jusqu'a reception d'un signal.
		// La goroutine "dort" ici sans consommer de CPU.
		s := <-quit

		app.logger.PrintInfo("caught signal", map[string]string{
			"signal": s.String(),
		})

		// Contexte avec timeout de 5 secondes pour le shutdown.
		// Si le shutdown n'est pas termine en 5s, les connexions sont coupees de force.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// srv.Shutdown() fait un GRACEFUL SHUTDOWN :
		// 1. Refuse les nouvelles connexions
		// 2. Attend que les requetes en cours se terminent
		// 3. Ferme le serveur proprement
		// Contrairement a srv.Close() qui coupe tout brutalement.
		err := srv.Shutdown(ctx)
		if err != nil {
			shutdownError <- err
		}

		app.logger.PrintInfo("completing background tasks", map[string]string{
			"addr": srv.Addr,
		})

		// app.wg.Wait() BLOQUE jusqu'a ce que le compteur WaitGroup soit a zero.
		// Garantit que tous les background jobs (envoi d'emails, etc.) sont termines
		// avant d'arreter le programme. Sans ca, un email pourrait ne jamais etre envoye.
		app.wg.Wait()
		shutdownError <- nil
	}()

	app.logger.PrintInfo("starting server", map[string]string{
		"addr": srv.Addr,
		"env":  app.config.env,
	})

	// ListenAndServe BLOQUE et attend les requetes.
	// Il retourne SEULEMENT quand le serveur s'arrete.
	// http.ErrServerClosed est retourne apres un Shutdown() reussi — c'est NORMAL.
	// Toute autre erreur est un vrai probleme (port occupe, permissions, etc.).
	err := srv.ListenAndServe()
	if !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	// <-shutdownError BLOQUE jusqu'a ce que la goroutine de shutdown envoie un message.
	// nil = shutdown reussi, error = probleme pendant le shutdown.
	err = <-shutdownError
	if err != nil {
		return err
	}

	app.logger.PrintInfo("stopped server", map[string]string{
		"addr": srv.Addr,
	})

	return nil
}

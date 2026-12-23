package main

import (
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/door"
	"github.com/gettack/tack/internal/state"
)

// statusJSON est la sortie de tack status --json. Des scripts la lisent :
// ajouter un champ est possible, en renommer un ne l'est pas.
type statusJSON struct {
	Project string `json:"project"`
	Config  string `json:"config"`
	// Live vaut null si rien n'est en production.
	Live *liveJSON `json:"live"`
	// Last vaut null si rien n'a été déployé.
	Last *lastJSON `json:"last"`
	// Running indique un déploiement en cours.
	Running bool `json:"running"`
	// Autodeploy et Door sont absents si tack.yml ne les demande pas.
	Autodeploy *healthJSON `json:"autodeploy,omitempty"`
	Door       *healthJSON `json:"door,omitempty"`
}

type liveJSON struct {
	Tag   string    `json:"tag"`
	ID    string    `json:"id"`
	Since time.Time `json:"since"`
	Slot  string    `json:"slot,omitempty"`
	Port  int       `json:"port,omitempty"`
}

type lastJSON struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Status     string     `json:"status"`
	Reason     string     `json:"reason,omitempty"`
	Tag        string     `json:"tag"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	By         string     `json:"by"`
}

type healthJSON struct {
	OK      bool   `json:"ok"`
	Problem string `json:"problem,omitempty"`
}

func health(err error) *healthJSON {
	if err != nil {
		return &healthJSON{Problem: err.Error()}
	}
	return &healthJSON{OK: true}
}

func printStatusJSON(stdout io.Writer, p *config.Project, store *state.Store, records []*state.Record) int {
	s := statusJSON{Project: p.Name, Config: p.Path}
	if tag, id := state.LiveVersion(records); tag != "" {
		s.Live = &liveJSON{Tag: tag, ID: id, Since: state.LiveSince(records), Slot: state.LiveSlot(records)}
		if p.Release != nil {
			s.Live.Port = p.Release.Ports[s.Live.Slot]
		}
	}
	if len(records) > 0 {
		r := records[0]
		s.Running = r.Running()
		s.Last = &lastJSON{ID: r.ID, Kind: r.Kind, Status: r.Status, Reason: r.Reason, Tag: r.Tag, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, By: r.Author()}
	}
	if p.Git.Autodeploy {
		followed, err := store.FollowStatus()
		switch {
		case err != nil:
			s.Autodeploy = health(err)
		case followed == nil:
			s.Autodeploy = &healthJSON{Problem: "nothing follows the branch"}
		default:
			s.Autodeploy = &healthJSON{OK: followed.Problem == "", Problem: followed.Problem}
		}
	}
	if p.Release != nil && p.Release.Door != nil {
		s.Door = health(door.Check(context.Background(), store.DoorSocket(), p.Release.Door.Listen, p.Release.Door.Protocols))
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return exitOnError(enc.Encode(s))
}

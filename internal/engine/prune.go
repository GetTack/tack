package engine

import (
	"context"
	"fmt"
	"slices"

	"github.com/gettack/tack/internal/docker"
	"github.com/gettack/tack/internal/logx"
	"github.com/gettack/tack/internal/state"
)

// composePrune supprime les images des services versionnés au-delà de
// compose.keep_images. Il ne touche qu'aux tags construits par tack (présents
// dans l'historique) et garde toujours la version en cours, la version en
// production et la cible de rollback.
func (d *deployment) composePrune(ctx context.Context, v vars, out *logx.Output) error {
	history, err := d.store.List()
	if err != nil {
		return err
	}
	tracked := state.DeployedTags(history)
	keep := keptTags(tracked, d.proj.Compose.KeepImages, d.rec.Tag, d.rec.PreviousTag, d.targetTag)
	env := v.list()
	failed := 0
	for _, repo := range d.proj.Compose.Repositories {
		tags, err := docker.ImageTags(ctx, env, repo)
		if err != nil {
			return err
		}
		for _, tag := range tags {
			if !slices.Contains(tracked, tag) || slices.Contains(keep, tag) {
				continue
			}
			ref := repo + ":" + tag
			if err := docker.RemoveImage(ctx, env, ref); err != nil {
				failed++
				fmt.Fprintf(out.Stderr, "%v\n", err)
				continue
			}
			fmt.Fprintf(out.Stdout, "supprimée : %s\n", ref)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d image(s) non supprimée(s)", failed)
	}
	return nil
}

// keptTags renvoie les tags à garder : les tags protégés, complétés par les
// plus récents de tracked jusqu'à keep tags au total.
func keptTags(tracked []string, keep int, protected ...string) []string {
	var kept []string
	for _, tag := range protected {
		if tag != "" && !slices.Contains(kept, tag) {
			kept = append(kept, tag)
		}
	}
	for _, tag := range tracked {
		if len(kept) >= keep {
			break
		}
		if !slices.Contains(kept, tag) {
			kept = append(kept, tag)
		}
	}
	return kept
}

# Décisions d'implémentation

Ce document recense les points où l'implémentation précise ou modifie la spécification MVP v0.4. Chaque écart est assumé. La spec doit être mise à jour en conséquence, ou le code corrigé.

## Écarts déjà identifiés dans le document de passation

1. **Budget du rollback.** `timeout` borne les étapes principales. Le rollback a son propre budget, de même durée : sinon, un rollback déclenché par le délai global n'aurait plus de temps pour s'exécuter. La spec disait « rollback compris ».
2. **Cible du rollback automatique.** C'est la version réellement en production d'après l'historique : dernier deploy `SUCCEEDED`, cible d'un deploy `ROLLED_BACK` ou d'un rollback manuel réussi, selon le plus récent. Elle n'est retenue que si elle diffère du tag déployé. À défaut, tack prend le dernier deploy `SUCCEEDED` d'un autre tag. La spec disait seulement « dernier deploy SUCCEEDED ».
3. **Erreur Git en préparation** (pas un dépôt, arbre modifié, divergence, mauvaise branche) : code 1, sans enregistrement.
4. **Exécution en root** : `deploy` et `rollback` préviennent et attendent 5 secondes, le temps d'annuler (code 6), même sans terminal. `--allow-root` supprime l'attente. `door`, qui tourne en permanence sans avoir besoin de root, le refuse sans cette option (code 4).
5. **Signaux pendant un rollback** : le premier avertit, le second arrête de force. Ils sont comptés depuis le début du rollback.
6. **État attendu par défaut** : `running` pour `compose.health`, `check.container.state` et `check.compose.state`.

## Décisions prises pendant la réécriture

7. **`--pull` relit `tack.yml`.** Si l'avance rapide change HEAD, la configuration est rechargée et revalidée : la version du commit déployé fait foi. Sans cela, un `tack deploy --pull` lancé par la CI exécuterait le `tack.yml` du commit précédent. Si le nom du projet change avec la mise à jour, tack s'arrête (code 4) : le verrou et l'historique pris sont ceux de l'ancien nom.
8. **Interruption pendant l'attente du verrou** (`--wait`) : code 6, sans enregistrement.
9. **Rollback manuel refusé à la confirmation** : code 1, sans enregistrement. Sans terminal et sans `--yes`, tack refuse aussi avec le code 1.
10. **Rollback manuel vers la version déjà en production** : accepté, après une question qui le signale (« Réappliquer »).
11. **Étape `uses`** : elle peut surcharger `name`, `timeout`, `on_fail`, `check` et `env`. `run`, `workdir` et `reversible` sont refusés.
12. **Raccourcis compose** : `compose/pull`, `compose/build`, `compose/up` et `compose/prune` sont interdits dans le bloc rollback, et `compose/rollback` ne s'emploie que là. `compose.services` doit lister au moins un service.
13. **Check de `compose/up`** : il interroge l'état toutes les 3 s, au plus pendant `health_timeout`, soit `ceil(health_timeout / 3s)` tentatives.
14. **`compose/prune`** : il garde les tags protégés (version en cours, version en production, cible de rollback), puis les tags les plus récents de l'historique, jusqu'à `keep_images` au total. Si `keep_images` est inférieur au nombre de tags protégés, ceux-ci sont tous gardés quand même.
15. **Healthcheck** : `health: healthy` exige un healthcheck déclaré dans le fichier compose. Un `HEALTHCHECK` défini seulement dans le Dockerfile n'est pas visible par `docker compose config`.
16. **Docker Compose v2 ou plus** : toute version majeure ≥ 2 du plugin `docker compose` est acceptée (la v5 l'est donc).
17. **Check `compose` avec `services: all`**, ou `services` absent : il porte sur tous les services de `docker compose config --services`. Chaque service doit avoir au moins un conteneur, et tous ses conteneurs (arrêtés compris) doivent être dans l'état attendu.
18. **Échec d'une étape `on_fail: abort` après l'activation** : l'état est `FAILED`, sans rollback, conformément à la spec. tack ajoute un avertissement : la production peut tourner sur la nouvelle version.
19. **Version en production** : les états `FAILED`, `ABORTED` et `ROLLBACK_FAILED` sont ignorés pour la déterminer, y compris quand l'échec a suivi une activation.
20. **Rétention** : `history.keep` ne supprime jamais l'enregistrement de la version en production, le dernier deploy `SUCCEEDED`, ni le dernier deploy `SUCCEEDED` différent de la version en production (la cible par défaut de `tack rollback`).
21. **Historique impossible à écrire en cours de route** : tack termine le déploiement, l'annonce aussitôt, puis sort avec le code 10, quel que soit l'état final. Un historique faux fausserait la cible des prochains rollbacks.
22. **Notification `started`** : elle part en arrière-plan. tack attend la fin de tous les envois avant de sortir, après avoir affiché le résumé. Les avertissements d'envoi s'affichent et vont au log, mais pas dans l'enregistrement, qui est déjà final à ce moment.
23. **Orphelins** : un orphelin marqué `ABORTED (process_lost)` reçoit sa notification `aborted` au lancement suivant, pour respecter la règle « exactement un événement final par déploiement ».
24. **`tack status`** : le déploiement en cours est déduit du dernier enregistrement et de l'existence de son processus. Tester le verrou pourrait, pendant un instant, faire échouer un déploiement lancé au même moment.
25. **`--allow-dirty`** : l'image est taguée avec le SHA court du commit, même si l'arbre contient des modifications. Un rollback vers ce tag restaure donc une version qui ne correspond à aucun commit. L'enregistrement porte `dirty: true`.
26. **Interpolation** : un `$` qui n'est suivi ni de `{` ni de `$` reste littéral.
27. **Format de `env_file`** : `CLE=valeur`, commentaires `#`, préfixe `export`, guillemets doubles (`\"`, `\\`, `\n`) ou simples (texte littéral). Aucune variable n'est développée, et les valeurs sur plusieurs lignes sont refusées.
28. **Validation des URL** : les champs `url` (checks et notifications) doivent donner, après interpolation, une URL `http(s)://` avec un hôte. Les variables `TACK_*` sont remplacées par une valeur fictive pendant la validation.
29. **`git.remote` et `git.branch`** ne peuvent pas commencer par `-`, pour qu'on ne puisse pas les faire passer pour une option de git.
30. **Bibliothèque YAML** : `go.yaml.in/yaml/v3`, la suite maintenue de `gopkg.in/yaml.v3`, qui est archivée. L'API est la même.

## Section `release`

31. **Emplacement en production** : il est déduit de l'historique (`slot`, `previous_slot`, `confirmed`), sans second fichier d'état qui pourrait le contredire.
32. **Point de non-retour** : `confirmed` est écrit sur disque après la surveillance et avant l'arrêt de l'ancienne version. Un processus disparu avant laisse l'ancienne version en marche : le déploiement suivant y renvoie d'abord le trafic. Une interruption après laisse la nouvelle version en production (`SUCCEEDED`, avec un avertissement).
33. **Cible du retour automatique** : toujours la version en production, même si on redéploie le même tag, puisqu'elle tourne encore.
34. **Rollback manuel** : la version cible ne tourne plus. Elle est donc essayée, basculée et surveillée comme une nouvelle version, sans les autres étapes. Les codes de sortie sont ceux d'un déploiement.
35. **Après `release`**, les étapes doivent être en `on_fail: continue` : l'ancienne version est arrêtée, un échec ne pourrait plus revenir en arrière.
36. **`stop` est lancé avant chaque essai**, et le port doit être libre : un reste d'essai répondrait au check à la place de la nouvelle version.
37. **Porte** : un relais TCP et UDP dans un processus séparé, commandé par un socket Unix réservé au groupe tack. Aucune règle de pare-feu ni de réseau Docker n'est modifiée. Une connexion TCP ouverte finit sur sa version ; un client UDP change de version quand la sienne ne répond plus.

38. **Panne commune** : avant de revenir en arrière, tack teste l'ancienne version avec `check` (et non `live_check`, qui peut viser l'adresse publique). Si elle répond, il teste une dernière fois la nouvelle : une panne commune a pu se terminer entre les deux. Si l'ancienne échoue aussi jusqu'à la fin de `watch`, l'état est `FAILED`, mais la nouvelle version est enregistrée comme étant en production, puisque le trafic y est.
39. **`watch_failures`** remplace `retries` pendant la surveillance. Un `retries` dans `live_check` donne un avertissement.

## Commandes

40. **`tack deploy`** est la seule façon de déployer, à la main comme en CI. `tack` sans commande ouvre l'interface dans un terminal et refuse ailleurs (code 4) ; suivi d'options (`tack --pull`), il refuse toujours et indique la bonne commande.
41. **`config_path`** est ajouté aux enregistrements : le chemin absolu de `tack.yml`. Les anciens enregistrements restent lisibles ; `tack list` affiche alors `-` pour le dossier, jusqu'au prochain déploiement ou avec `--scan`.
42. **`tack list`** ne compte que les conteneurs de la section `compose`. Avec `release`, ils sont lancés par le script `start` : tack ne sait pas les nommer et affiche `-`. Un projet illisible est signalé sans masquer les autres.
43. **`tack list --scan`** explore quatre niveaux, sans suivre les liens symboliques ni entrer dans les dossiers cachés, `node_modules` et `vendor`. L'historique étant rangé par nom, deux dossiers de même nom sont signalés.

## Auteur d'un déploiement

44. **`triggered_by` est le compte effectif du processus**, pas `$USER`, que chacun choisit. Un compte absent de `/etc/passwd` s'affiche `uid:N` : sans cgo, Go se rabattrait sinon sur `$USER`. `sudo -u deployer` donne `deployer` : `$SUDO_USER` serait aussi falsifiable.
45. **`origin`** est séparé du compte : `user`, ou `ci` si `$CI` est défini. Un enregistrement sans `origin` est antérieur et s'affiche « non vérifié ».
46. **Propriétaire du fichier** : l'historique est modifiable par le groupe `tack`, mais seul root peut donner un fichier à un autre compte. Un propriétaire différent de l'auteur est donc signalé. La reprise d'un orphelin réécrit son fichier : `recovered_by` note le compte qui l'a fait. Un compte supprimé depuis déclenche aussi l'alerte, avec `uid:N`.

## Interface et mise à jour

47. **L'interface ne déploie pas elle-même** : elle lance `tack deploy` ou `tack rollback --yes` dans une session séparée, puis suit l'enregistrement et le log. La quitter, ou perdre la connexion SSH, n'arrête donc pas un déploiement. Déployer demande toujours de passer par le plan.
48. **Interrompre depuis l'interface** envoie un SIGINT après confirmation, une seule fois, et jamais pendant un retour en arrière : un second signal le couperait.
49. **Tout texte affiché est nettoyé** (`internal/tui/canvas.go`) : un log ou un message de commit ne peut pas envoyer de séquence au terminal.
50. **L'ID d'un enregistrement vient du nom de son fichier**, pas de son contenu, qui est modifiable par le groupe `tack` et sert à construire des chemins. L'interface affiche le chemin de `tack.yml` avant de déployer, car ce chemin vient aussi de l'historique.
51. **`tack update`** vérifie la signature minisign en Go : exiger `minisign` aurait poussé à s'en passer. Le numéro de version n'étant pas signé, le binaire est lancé avec `version` avant de remplacer l'ancien. Rien ne se met à jour tout seul.
52. **Bubble Tea v2** dessine l'interface. Elle demande Go 1.26 pour compiler, ce qui ne change rien pour un binaire publié.

## Projets sans Git

53. **Git n'est pas obligatoire.** tack a besoin d'un nom unique par version, pas d'un commit. Sans dépôt, le tag est l'ID de l'enregistrement, donc la date UTC : `sha` reste vide, sans faux SHA. On perd le lien entre une version et son code exact, ce que tack affiche (« sans Git, version datée »).
54. **Un dépôt illisible n'est pas une absence de dépôt.** Si un `.git` existe dans le dossier ou un parent, tack refuse de déployer plutôt que de passer en silence aux versions datées.

## Arrêt d'un projet

55. **`compose/stop` et non `compose/down`** : `down` supprime les conteneurs et détache leurs volumes anonymes. Une base de données paraîtrait vide au démarrage suivant. Contrepartie : un service en `restart: always` repart avec Docker.
56. **Un arrêt est un enregistrement** de type `down`. Il efface la version en production, et l'échec d'un déploiement suivant ne relance rien : l'utilisateur avait choisi l'arrêt.
57. **Après un arrêt, l'essai évite l'emplacement que la porte ou le proxy vise encore**, sinon des visiteurs atteindraient une version pas encore testée.
58. **Le modèle de `tack init` ne se déploie pas tel quel** (`A_REMPLACER`) : des `echo` donnaient l'impression d'un vrai déploiement.

## Question ouverte

- **Rollback depuis un git worktree** au SHA cible, pour que le rollback utilise les fichiers compose de l'ancienne version. Hors MVP. À avancer si les fichiers compose changent souvent.

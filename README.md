# tack

`tack` remplace une suite de commandes de déploiement manuelles par une seule commande, `tack deploy`.

Il lit un fichier versionné `tack.yml`, exécute les étapes dans l'ordre et vérifie que chacune a vraiment produit le résultat attendu (checks HTTP, TCP, conteneur, Compose, commande). Il revient automatiquement à la version précédente en cas d'échec ou d'interruption, puis prévient par Discord, Slack, Telegram, ntfy ou webhook.

```
$ tack deploy
kalendoo · a1b2c3d (main) · srv2
▸ build ............................ OK 1m01s
▸ migrate .......................... OK 3s
▸ up ............................... FAILED 34s
  check http : statut 502 (attendu : 200) après 10 tentatives
↺ rollback vers e4f5a6b
  ▸ up-previous ...................... OK 9s
✗ ROLLED_BACK en 1m42s (step_failed) · log : tack logs 20261214-153012-a1b2c3d
```

## Principes

- **Un binaire, un fichier, une commande.** Pas d'agent, pas de base de données, pas d'interface web : l'interface est dans le terminal.
- **La logique de déploiement vit dans le dépôt** (`tack.yml`). Les secrets restent hors du dépôt (`env_file`).
- **Explicite plutôt que magique.** tack n'invente aucune étape. Un rollback n'existe que s'il est décrit, ou fourni par la section `compose` ou `release`, et `tack plan` l'affiche toujours.
- **Agnostique.** tack exécute des commandes shell. Docker est le cas principal, pas une obligation.
- **Échouer bruyamment.** Chaque issue a son code de sortie, chaque déploiement a son log complet et sa notification.

### Et les autres outils ?

- [Kamal](https://kamal-deploy.org) pilote des conteneurs sur des serveurs distants, depuis votre machine, avec son propre proxy.
- [Coolify](https://coolify.io) est une plateforme auto-hébergée avec une interface web.
- Tako CLI installe un agent sur chaque serveur et gère un proxy, un réseau maillé WireGuard et plusieurs serveurs.

tack reste plus petit : il s'exécute **sur** le serveur, à la demande (à la main, ou en SSH depuis la CI), et ne laisse rien tourner entre deux déploiements, sauf la [porte](docs/blue-green.md) si vous l'utilisez. Il ne gère pas plusieurs serveurs.

## Installation

Linux amd64 ou arm64, avec `curl`, `tar`, `sha256sum` et `git`. Lancez la commande en root ou avec un compte qui a `sudo` :

```sh
curl -fsSL https://tack.naosis.me/install.sh | sh
# version figée :
curl -fsSL https://tack.naosis.me/install.sh | sh -s -- --version 0.1.0
```

Le script installe `/usr/local/bin/tack` et crée le groupe système `tack`, `/etc/tack` (`root:tack 0750`, pour les secrets) et `/var/lib/tack` (`root:tack 2770`, pour l'historique). Il propose ensuite d'ajouter votre compte au groupe `tack`.

Il vérifie la somme SHA-256 de l'archive. Si `minisign` est installé, il vérifie aussi la signature de `SHA256SUMS`. Il n'installe jamais Docker et ne touche ni à SSH, ni au pare-feu, ni aux services. 

### Mise à jour

```sh
sudo tack update          # installe la dernière version
tack update --check       # dit seulement si elle existe
```

`tack update` télécharge la version depuis GitHub Releases et vérifie toujours sa signature, sans avoir besoin de `minisign`. En cas de doute, l'ancienne version reste en place. Un `tack door` déjà lancé garde l'ancienne version jusqu'à son redémarrage. Relancer `install.sh` met aussi tack à jour ; c'est le seul moyen depuis la 0.1.0.

L'interface demande à GitHub, à chaque ouverture, si une version plus récente existe. `TACK_NO_UPDATE_CHECK=1` l'en empêche.

`curl | sh` revient à faire confiance à `tack.naosis.me`.

### Installation manuelle

Pour ne pas faire confiance au serveur de téléchargement :

```sh
# 1. Lire le script et vérifier sa signature
curl -fsSLO https://tack.naosis.me/install.sh
curl -fsSLO https://tack.naosis.me/install.sh.minisig
minisign -Vm install.sh -P RWQ2x6DLm0vW6V/SOdFXOrSk+cgV5ZWn29xQtwWEjRyLfxybgveMHU1U
less install.sh
sh install.sh

# 2. Ou sans script, depuis GitHub Releases
curl -fsSLO https://github.com/gettack/tack/releases/latest/download/tack_linux_amd64.tar.gz
curl -fsSLO https://github.com/gettack/tack/releases/latest/download/SHA256SUMS
curl -fsSLO https://github.com/gettack/tack/releases/latest/download/SHA256SUMS.minisig
minisign -Vm SHA256SUMS -P RWQ2x6DLm0vW6V/SOdFXOrSk+cgV5ZWn29xQtwWEjRyLfxybgveMHU1U
sha256sum -c --ignore-missing SHA256SUMS
tar -xzf tack_linux_amd64.tar.gz tack
sudo install -m 0755 -o root -g root tack /usr/local/bin/tack
sudo groupadd --system tack
sudo install -d -m 0750 -o root -g tack /etc/tack
sudo install -d -m 2770 -o root -g tack /var/lib/tack
sudo usermod -aG tack "$USER"
```

Pour désinstaller : `sudo tack uninstall`. Avec `--purge`, la commande supprime aussi `/etc/tack` et `/var/lib/tack`, après confirmation.

## Démarrage rapide avec Docker Compose

Dans `compose.yml`, chaque service versionné doit avoir `${TACK_TAG}` pour tag d'image. C'est ce qui permet de revenir à une version précédente sans reconstruire :

```yaml
services:
  api:
    build: .
    image: kalendoo-api:${TACK_TAG:-dev}
    healthcheck:
      test: ["CMD", "wget", "-qO-", "http://localhost:3000/health"]
  db:
    image: postgres:16
```

Puis, dans le dépôt :

```sh
tack init        # génère tack.yml à partir de compose.yml
tack validate    # vérifie tack.yml, env_file et le fichier compose
tack plan        # montre ce qui serait fait, sans rien exécuter
tack deploy      # déploie
```

Le `tack.yml` minimal pour Compose :

```yaml
version: 1
name: kalendoo
env_file: /etc/tack/kalendoo.env

compose:
  services: [api]
  health: healthy
  keep_images: 5

steps:
  - uses: compose/build
  - name: migrate
    run: docker compose run --rm api npm run migrate
    reversible: false
  - uses: compose/up
  - uses: compose/prune
# Pas de bloc rollback : compose/rollback est utilisé par défaut.
```

## tack.yml

```yaml
version: 1                        # requis, seule valeur acceptée
name: kalendoo                    # requis : a-z, 0-9, -, 2 à 40 caractères, unique par serveur
env_file: /etc/tack/kalendoo.env  # CLE=valeur, chemin absolu, jamais lisible par tous
timeout: 30m                      # durée maximale des étapes (défaut 30m)

git:
  remote: origin                  # défaut
  branch: main                    # défaut
  pull: false                     # true : fetch + merge --ff-only avant de déployer

steps:
  - name: build
    run: docker compose build     # lancé par /bin/sh, précédé de set -e
    timeout: 10m                  # run + check (défaut 10m)

  - name: migrate
    run: docker compose run --rm api npm run migrate
    reversible: false             # le rollback avertira qu'il ne l'annule pas

  - name: up
    run: docker compose up -d
    check:
      http:
        url: http://127.0.0.1:3000/health
        status: 200               # entier ou liste
        contains: ok              # optionnel
      retries: 10                 # défaut 10
      interval: 3s                # défaut 3s
      start_period: 5s            # défaut 0s
      attempt_timeout: 5s         # défaut 5s
    on_fail: rollback             # étape d'activation

  - name: cleanup
    run: docker image prune -f
    on_fail: continue             # avertissement, on continue

rollback:
  steps:
    - name: up-previous
      run: docker compose up -d --no-build
      check:
        http: { url: http://127.0.0.1:3000/health, status: 200 }

down:                             # ce que lance tack down
  steps:
    - name: stop
      run: docker compose stop

notify:
  on: [succeeded, failed, rolled_back, rollback_failed, aborted]
  channels:
    - type: discord
      url: ${DISCORD_WEBHOOK_URL}

history:
  keep: 20
```

Champs d'une étape :

| Champ | Défaut | Rôle |
|---|---|---|
| `name` | requis, sauf avec `uses` | unique, `[a-z0-9-]` |
| `run` | | script shell (`set -e`). Optionnel si l'étape a un `check` ou un `uses` |
| `uses` | | raccourci `compose/*`, exclusif avec `run` |
| `workdir` | dossier du projet | relatif ou absolu |
| `env` | | variables propres à l'étape |
| `timeout` | `10m` | durée maximale de `run` + `check` |
| `check` | | lancé seulement si `run` a réussi |
| `on_fail` | `abort` | `abort`, `rollback` (étape d'activation) ou `continue` |
| `reversible` | `true` | informatif : le rollback signale qu'une étape `false` exécutée n'est pas annulée |

Checks : chaque check contient exactement un type.

| Type | Paramètres | Réussit si |
|---|---|---|
| `http` | `url`, `method` (`GET`), `status` (`200`), `contains`, `headers`, `insecure` | statut attendu et corps contenant `contains`. Les redirections ne sont pas suivies, aucun proxy n'est utilisé |
| `tcp` | `host` (`127.0.0.1`), `port` | la connexion s'établit |
| `container` | `name`, `state` (`running` ou `healthy`) | état lu par `docker inspect` |
| `compose` | `services` (liste ou `all`), `state` | tous les conteneurs des services sont dans l'état attendu |
| `command` | `run` | code de sortie 0 |

### Variables

Chaque étape reçoit l'environnement du processus, puis `env_file`, puis les variables intégrées, puis l'`env` de l'étape. En cas de conflit, la dernière source l'emporte.

| Variable | Valeur |
|---|---|
| `TACK_NAME` | nom du projet |
| `TACK_ID` | identifiant du déploiement (`20261214-153012-a1b2c3d`) |
| `TACK_SHA`, `TACK_SHA_SHORT` | commit déployé ; vides sans dépôt Git |
| `TACK_TAG` | SHA court, ou date du déploiement sans dépôt Git (`20261223-021500`) ; pendant un rollback, le tag de la version restaurée ; pendant un arrêt, celui de la version arrêtée |
| `TACK_PREVIOUS_TAG` | version remplacée |
| `TACK_BRANCH` | branche courante |
| `TACK_KIND` | `deploy`, `rollback` ou `down` |
| `TACK_TRIGGERED_BY` | compte Linux qui a lancé tack, établi par le système (`$USER` est ignoré) |

tack n'interpole pas `run` : c'est le shell qui développe `$VAR`. tack interpole `${VAR}` uniquement dans les champs non shell, c'est-à-dire les paramètres de `check` (sauf `command`) et les champs de `notify`. `$$` y donne un `$` littéral, et une variable inconnue est une erreur de validation.

### Raccourcis Compose

| Raccourci | Effet | `on_fail` par défaut |
|---|---|---|
| `compose/pull` | `docker compose pull <services>` | `abort` |
| `compose/build` | `docker compose build <services>` (images taguées `TACK_TAG`) | `abort` |
| `compose/up` | `up -d --no-build`, puis attend que les services soient dans l'état `compose.health` (limite `health_timeout`, 2m par défaut). Étape d'activation | `rollback` |
| `compose/rollback` | comme `up`, avec `TACK_TAG` = la cible. Réservé au bloc `rollback` | |
| `compose/stop` | `docker compose stop` : arrête tous les services du fichier, sans rien supprimer. Réservé au bloc `down` | `abort` |
| `compose/prune` | supprime les images des services au-delà de `keep_images` | `continue` |

Une étape `uses` peut surcharger `name`, `timeout`, `on_fail`, `check` et `env`, mais pas `run`.

`tack validate` refuse un service versionné dont l'image n'a pas `${TACK_TAG}` pour tag. Il refuse aussi `health: healthy` pour un service sans healthcheck déclaré dans le fichier compose : un `HEALTHCHECK` défini dans le Dockerfile n'est pas détecté.

`compose/prune` ne supprime que des tags construits par tack, c'est-à-dire présents dans l'historique. Il garde toujours la version en cours, la version en production et la cible de rollback.

> ⚠ **`docker image prune -a` casse le rollback** : il supprime les images des versions précédentes. Utilisez `compose/prune`, ou `docker image prune` sans `-a`.

### Essai à côté de la production : `release`

Avec la section `release`, la nouvelle version démarre **à côté** de l'ancienne, sans recevoir de trafic. Si elle répond, tack bascule le trafic sans rien redémarrer, la surveille, puis arrête l'ancienne. Sinon, il la retire : la production n'a pas été touchée.

```yaml
steps:
  - uses: release

release:
  ports: [3001, 3002]             # un port local par emplacement (a, b)
  door:                           # la porte de tack, lancée par « tack door »
    listen: 0.0.0.0:3000
    protocols: [tcp]              # tcp (défaut), udp ou les deux
  # switch: ./deploy/switch.sh    # à la place de door : votre propre bascule
  start: ./deploy/start.sh        # reçoit TACK_SLOT, TACK_PORT et TACK_TAG
  stop: ./deploy/stop.sh          # doit réussir même si rien ne tourne
  check:                          # sur l'essai, avant la bascule
    http: { url: "http://127.0.0.1:${TACK_PORT}/health" }
  watch: 30s                      # surveillance après la bascule (défaut 30s)
  watch_failures: 3               # échecs de suite avant de revenir (défaut 3)
  # live_check: ...               # check de la surveillance (défaut : check)
```

`uses: release` produit quatre étapes : `trial`, `switch`, `watch`, `stop-old`. Pendant `watch`, tack relance son check. Après `watch_failures` échecs de suite, il teste aussi l'ancienne version, qui tourne encore : si elle répond, le trafic y revient ; sinon, rien ne bouge, car la cause est ailleurs. tack ne regarde pas les erreurs reçues par les visiteurs. `TACK_SLOT` et `TACK_PORT` n'existent que dans cette section. Le guide complet, avec et sans Docker, est dans [docs/blue-green.md](docs/blue-green.md).

## Commandes

| Commande | Rôle |
|---|---|
| `tack` | ouvre l'interface |
| `tack deploy` | déploie le commit courant, ou le dossier tel quel sans dépôt Git |
| `tack list [--scan DOSSIER]` | projets du serveur : version en production, dernier déploiement, conteneurs de la section `compose` ; `--scan` ajoute ceux jamais déployés |
| `tack plan` | simulation : source, version en prod, cible de rollback, étapes développées, checks, notifications |
| `tack validate` | valide `tack.yml` et `env_file` |
| `tack init` | génère un `tack.yml` (modèle Compose si un fichier compose existe). Le modèle générique contient des `A_REMPLACER` : tack refuse de déployer tant qu'il en reste |
| `tack rollback [id\|sha] [--yes]` | revient à une version déployée avec succès (confirmation demandée) |
| `tack down [--yes]` | arrête ce que le projet a déployé (confirmation demandée) |
| `tack status` | version en production, dernier déploiement, déploiement en cours |
| `tack history [-n N]` | liste des déploiements |
| `tack logs [id]` | log d'un déploiement (le dernier par défaut) |
| `tack door` | fait tourner la porte de `release.door` (à confier à systemd) |
| `tack notify test` | envoie un message de test à chaque canal |
| `tack version`, `tack uninstall [--purge]` | |
| `tack update [--check]` | installe la dernière version publiée, après vérification de sa signature |

Options : `-f/--file`, `--pull`, `--allow-dirty`, `--wait <durée>`, `--no-notify`, `--allow-root`, `-v`, `-y/--yes`, `-n`, `--scan`.

`tack` sans commande ne déploie jamais : dans un terminal, il ouvre l'interface ; sans terminal (CI, cron), il refuse avec le code 4.

### Interface

`tack` montre tous les projets du serveur : version en ligne, commits à déployer, conteneurs et leur charge, derniers déploiements et qui les a lancés. On y déploie (`d`), on revient en arrière (`r`), on arrête un projet (`x`), on lit les logs (`l`) ; `?` liste les touches. Il faut un terminal de 80 × 24 au moins.

Déployer passe toujours par le plan, puis une confirmation. Le déploiement tourne à part : quitter l'interface ou perdre la connexion SSH ne l'arrête pas. `s` cherche les projets jamais déployés d'un dossier.

L'adresse affichée est celle de la porte, ou les ports publiés par Docker (section `compose`). Sinon, tack ne connaît que l'adresse du dernier check, et l'affiche comme « testé sur ».

### Arrêter un projet

`tack down` lance le bloc `down`. Sans ce bloc, la section `release` arrête ses deux emplacements avec `release.stop`, et la section `compose` arrête tous les services du fichier. Sans rien de tout cela, tack refuse et montre quoi écrire.

- tack ne supprime ni image, ni conteneur, ni volume de lui-même ; un bloc `down` fait ce que vous y écrivez.
- `tack deploy` ou `tack rollback` remettent le projet en ligne. Si ce déploiement échoue, tack ne relance pas la version arrêtée.
- La porte reste ouverte et ferme les connexions reçues : c'est un service à part.
- Avec `restart: always`, Docker relance un conteneur arrêté au redémarrage du serveur. Préférez `restart: unless-stopped`.

| Code | Sens |
|---|---|
| 0 | `SUCCEEDED` |
| 1 | `FAILED` : échec sans rollback, refus Git, aucune version précédente |
| 2 | `ROLLED_BACK` : échec ou interruption, puis retour réussi |
| 3 | `ROLLBACK_FAILED` : **intervention manuelle requise** |
| 4 | configuration invalide, commande manquante ou inconnue, `tack door` en root |
| 5 | verrou détenu par un autre déploiement (`--wait 5m` pour attendre) |
| 6 | `ABORTED` : interrompu avant l'activation |
| 10 | erreur interne, par exemple un historique impossible à écrire |

## Déroulement d'un déploiement

1. Validation de `tack.yml` (code 4 en cas d'erreur, sans enregistrement).
2. Verrou du projet (code 5 s'il est déjà pris).
3. Reprise après crash : un déploiement resté en cours, dont le processus a disparu (`kill -9`, redémarrage), passe à `ABORTED` avec `reason: process_lost`.
4. Source Git. Un arbre modifié est refusé sans `--allow-dirty`. Avec `--pull`, tack fait `fetch` puis `merge --ff-only`, jamais de `reset`, et refuse un historique divergé sans rien modifier. Si le commit a changé, `tack.yml` est relu. Sans dépôt Git, la version porte la date du déploiement : tout marche, sauf `--pull`, la liste des commits à déployer et le refus d'un arbre modifié. Un dépôt présent mais illisible reste une erreur.
5. Étapes. Chaque script tourne dans son propre groupe de processus.

**Étape d'activation** : c'est une étape avec `on_fail: rollback`. Dès qu'elle démarre, la production a pu changer : un échec ou une interruption déclenche alors le rollback.

**Cible du rollback** : la version réellement en production d'après l'historique, si elle diffère de celle qu'on déploie. À défaut, le dernier déploiement réussi d'un autre tag. S'il n'y en a aucun, le déploiement est `FAILED` avec « aucune version précédente ».

**Interruptions.**
- Au premier `Ctrl-C` ou `SIGTERM`, ou au dépassement de `timeout`, l'étape en cours reçoit SIGTERM, puis SIGKILL 10 s plus tard. Ensuite, c'est un rollback si l'activation a commencé, `ABORTED` sinon.
- Pendant un rollback, un premier signal ne fait qu'avertir ; un second l'arrête de force (`ROLLBACK_FAILED`).
- `SIGHUP` est ignoré : une connexion SSH coupée ne laisse pas un déploiement à moitié fait.

**Le rollback n'annule rien en base de données.** Une migration ne doit jamais casser la version précédente : ajoutez des colonnes avant de les utiliser, retirez-les un déploiement plus tard. Le rollback s'exécute aussi avec les fichiers du commit **actuel** (`compose.yml` compris).

## Historique, logs et secrets

```
/var/lib/tack/<name>/           ($TACK_STATE_DIR pour changer la racine)
  lock                          verrou (flock)
  deployments/<id>.json         un enregistrement par déploiement, écrit de façon atomique
  logs/<id>.log                 log horodaté : sortie des commandes, tentatives de check
```

`history.keep` fixe le nombre d'enregistrements gardés. La version en production et le dernier déploiement réussi ne sont jamais supprimés.

Toute valeur de `env_file` d'au moins 6 caractères est remplacée par `***` dans la console, les logs, l'historique et les notifications. C'est une protection de dernier recours : un secret encodé (base64…) ou découpé passe au travers.

Par défaut, la sortie des commandes est repliée, et seules ses 20 dernières lignes s'affichent en cas d'échec. Avec `-v`, ou quand `$CI` est défini, elle s'affiche en entier.

## Notifications

```yaml
notify:
  on: [succeeded, failed, rolled_back, rollback_failed, aborted]   # filtre global ; started est désactivé par défaut
  channels:
    - type: discord
      url: ${DISCORD_WEBHOOK_URL}
    - type: slack
      url: ${SLACK_WEBHOOK_URL}
    - type: telegram
      bot_token: ${TG_BOT_TOKEN}
      chat_id: ${TG_CHAT_ID}
    - type: ntfy
      url: https://ntfy.sh          # défaut
      topic: ${NTFY_TOPIC}
      token: ${NTFY_TOKEN}          # optionnel
    - type: webhook
      url: ${WEBHOOK_URL}
      secret: ${WEBHOOK_SECRET}     # optionnel : signature HMAC
      on: [failed, rollback_failed] # remplace le filtre global pour ce canal
```

Un échec d'envoi ne change ni l'état ni le code de sortie : il devient un avertissement. Chaque canal a droit à 3 tentatives de 5 s au plus, et les canaux sont notifiés en parallèle. Un canal injoignable ajoute au plus une vingtaine de secondes.

Le webhook générique envoie un `POST` JSON avec les champs `event`, `project`, `deployment_id`, `kind`, `status`, `reason`, `host`, `sha`, `branch`, `triggered_by`, `origin` (`user` ou `ci`), `failed_step`, `error`, `warnings`, `rollback{target_id,target_tag}`, `started_at`, `finished_at` et `duration_ms`. Les en-têtes `X-Tack-Event` et `X-Tack-Signature: sha256=<HMAC-SHA256 hex du corps>` l'accompagnent. Le récepteur doit comparer la signature en temps constant ; voir [SECURITY.md](SECURITY.md).

## Intégration continue

La CI rejoint le serveur (ici par Tailscale) et lance `tack deploy` en SSH. Le code de sortie fait passer le job au vert ou au rouge. Si le job est annulé, SSH coupe la connexion, mais le déploiement va au bout.

```yaml
name: deploy
on: { push: { branches: [main] } }
concurrency: { group: deploy-prod, cancel-in-progress: false }
jobs:
  deploy:
    runs-on: ubuntu-latest
    steps:
      - uses: tailscale/github-action@v3
        with:
          oauth-client-id: ${{ secrets.TS_OAUTH_CLIENT_ID }}
          oauth-secret: ${{ secrets.TS_OAUTH_SECRET }}
          tags: tag:ci
      - name: Clé SSH
        run: |
          install -m 700 -d ~/.ssh
          echo "${{ secrets.TACK_SSH_KEY }}" > ~/.ssh/id_ed25519
          chmod 600 ~/.ssh/id_ed25519
          echo "${{ secrets.TACK_KNOWN_HOSTS }}" > ~/.ssh/known_hosts
      - run: ssh deployer@srv2 'cd /opt/kalendoo && tack deploy --pull --wait 5m'
```

Vérifiez les versions des actions avant de copier cet exemple.

## Blue-green

La section `release` fait du blue-green avec la porte de tack ou avec votre propre proxy. Voir [docs/blue-green.md](docs/blue-green.md).

## Sécurité

À lire avant d'installer tack : [SECURITY.md](SECURITY.md). En bref :
- `tack.yml` exécute des commandes : pousser sur la branche déployée revient à exécuter du code sur le serveur. Protégez cette branche.
- Être membre du groupe `docker` équivaut à être root.
- En root, tack prévient et attend 5 secondes avant de déployer ; `--allow-root` supprime cette attente.

## Développement

```sh
make build   # binaire statique ./tack
make test    # go test -race ./...
make lint    # go vet + golangci-lint
```

Go 1.26 ou plus. Les dépendances directes sont `go.yaml.in/yaml/v3`, `charm.land/bubbletea/v2` et `github.com/charmbracelet/x/ansi` (interface), et `golang.org/x/crypto` (signature des mises à jour). Les tests de bout en bout du moteur (`internal/engine`) exécutent de vrais scripts dans de vrais dépôts Git, avec un faux `docker` placé dans le `PATH`. Les décisions prises pendant l'implémentation sont dans [docs/decisions.md](docs/decisions.md).

## Licence

[MIT](LICENSE)

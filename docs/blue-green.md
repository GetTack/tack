# Tester à côté, puis basculer

Avec la section `release`, deux versions tournent côte à côte le temps du déploiement. Chacune a son **emplacement**, `a` ou `b`, et son port local. La production occupe l'un, l'essai se fait dans l'autre.

1. `trial` : tack nettoie l'emplacement libre, y démarre la nouvelle version et la teste. Aucun visiteur ne la voit. En cas d'échec, il la retire : la production n'a pas bougé.
2. `switch` : les nouvelles connexions vont vers la nouvelle version. Rien n'est redémarré.
3. `watch` : tack la surveille avec son check. Trois échecs de suite (`watch_failures`), et le trafic revient vers l'ancienne, qui tourne encore, à condition qu'elle réponde.
4. `stop-old` : l'ancienne version est arrêtée.

`tack plan` montre l'emplacement qui servira, et `tack status` celui qui est en production.

## Avant de commencer

- **Votre application doit pouvoir tourner en double.** Ce n'est pas le cas avec une base SQLite, ou un serveur de jeu qui possède son monde : gardez alors des étapes classiques.
- **Migrations compatibles avec les deux versions.** Elles partagent la même base. Ajoutez d'abord, retirez un déploiement plus tard.
- **Jamais de workers ni de crons en double.** Faites-les tourner à part, en un seul exemplaire.
- **Mémoire ×2** pendant le déploiement.

## Quand tack revient-il en arrière ?

Seul le check de tack compte, pas les erreurs reçues par vos visiteurs.

| Pendant la surveillance | tack |
|---|---|
| un échec isolé | continue : une réussite remet le compteur à zéro |
| `watch_failures` échecs de suite, l'ancienne version répond | revient (`ROLLED_BACK`, code 2) |
| les deux versions échouent, puis la nouvelle se rétablit | continue |
| les deux échouent encore à la fin de `watch` | laisse le trafic sur la nouvelle, garde l'ancienne en marche et vous prévient (`FAILED`, code 1) |

Après `watch`, tack ne surveille plus : utilisez `tack rollback`.

Pour repérer une version qui répond mais se trompe souvent, donnez à `live_check` votre propre commande :

```yaml
  watch: 2m
  live_check:
    command: { run: ./deploy/error-rate.sh "$TACK_SLOT" }   # code 0 : tout va bien
    interval: 10s
```

## La porte

La porte écoute l'adresse publique et relaie le trafic, TCP ou UDP, vers la version en production. C'est un processus permanent :

```ini
# /etc/systemd/system/kalendoo-door.service
[Unit]
Description=Porte tack de kalendoo
After=network.target

[Service]
User=deployer
Group=tack
ExecStart=/usr/local/bin/tack door -f /opt/kalendoo/tack.yml
Restart=always
LimitNOFILE=65536
# Seulement pour un port inférieur à 1024 :
AmbientCapabilities=CAP_NET_BIND_SERVICE

[Install]
WantedBy=multi-user.target
```

À savoir :

- **L'application voit `127.0.0.1` comme adresse du client.** Si elle a besoin de la vraie, mettez votre proxy web devant et utilisez `switch` (plus bas).
- **Une connexion TCP ouverte finit sur sa version**, jusqu'à `stop-old`. Pour laisser plus de temps aux longues connexions, augmentez `watch`.
- **UDP** : un client en cours d'échange reste sur l'ancienne version jusqu'à son arrêt, puis passe à la nouvelle. Il n'atteint jamais un essai. Un paquet peut se perdre à ce moment.
- **Redémarrer la porte coupe les connexions ouvertes.** Elle n'a pas à l'être pour déployer, seulement si `listen`, `protocols` ou `ports` changent, ou pour mettre tack à jour.
- L'application doit écouter en IPv4 sur `127.0.0.1` ou `0.0.0.0`.

**Première mise en place** : votre version actuelle occupe sans doute déjà le port public. Il faut l'arrêter avant d'ouvrir la porte, puis lancer `tack deploy` : c'est la seule coupure.

## Sans Docker

Avec un service systemd par emplacement (`kalendoo@a`, `kalendoo@b`) qui lit son port et son dossier dans un fichier :

```yaml
release:
  ports: [3001, 3002]
  door: { listen: "0.0.0.0:3000" }
  start: |
    mkdir -p "/opt/kalendoo/slots/$TACK_SLOT"
    cp -R build/. "/opt/kalendoo/slots/$TACK_SLOT/"
    echo "PORT=$TACK_PORT" > "/opt/kalendoo/slots/$TACK_SLOT.env"
    sudo systemctl start "kalendoo@$TACK_SLOT"
  stop: |
    sudo systemctl stop "kalendoo@$TACK_SLOT"
    rm -rf "/opt/kalendoo/slots/$TACK_SLOT"
  check:
    http: { url: "http://127.0.0.1:${TACK_PORT}/health" }
```

`tack rollback` relance `start` avec le `TACK_TAG` à restaurer. Pour qu'il fonctionne ici, gardez un dossier par version (`builds/$TACK_TAG`) et copiez celui-là.

## Avec Docker Compose

Chaque emplacement est un projet Compose distinct, donc un réseau virtuel distinct. La base vit dans un autre projet et partage un réseau externe (`docker network create kalendoo-data`).

```yaml
# compose.yml : l'application seule
services:
  api:
    build: .
    image: kalendoo-api:${TACK_TAG:-dev}
    restart: unless-stopped
    ports: ["127.0.0.1:${TACK_PORT:-0}:3000"]
    networks: [default, data]
networks:
  data: { name: kalendoo-data, external: true }
```

```yaml
# tack.yml
version: 1
name: kalendoo
compose:
  services: [api]
steps:
  - uses: compose/build
  - uses: release
  - uses: compose/prune
release:
  ports: [3001, 3002]
  door: { listen: "0.0.0.0:3000" }
  start: docker compose -p "kalendoo-$TACK_SLOT" up -d --no-build
  stop: docker compose -p "kalendoo-$TACK_SLOT" down
  check:
    http: { url: "http://127.0.0.1:${TACK_PORT}/health" }
```

Pour un service UDP, ajoutez `/udp` au port publié.

## Avec votre propre proxy

`switch` remplace `door`. Le script reçoit l'emplacement qui doit recevoir le trafic. tack le relance avec l'ancien emplacement pour revenir en arrière : il doit donc pouvoir être rejoué sans risque. Exemple avec nginx :

```yaml
release:
  ports: [3001, 3002]
  switch: |
    echo "server 127.0.0.1:$TACK_PORT;" > /etc/nginx/kalendoo-upstream.conf
    sudo nginx -t
    sudo nginx -s reload
  # start, stop, check : comme plus haut
  live_check:                     # surveille à travers nginx
    http: { url: "http://127.0.0.1/health" }
```

```nginx
upstream kalendoo { include /etc/nginx/kalendoo-upstream.conf; }
server {
    listen 80;
    location / { proxy_pass http://kalendoo; }
}
```

Essayez toujours votre configuration avec `tack plan`, puis sur un serveur de test, avant la production.

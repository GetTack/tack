# Sécurité

## Signaler une vulnérabilité

Ne publiez pas de ticket public. Utilisez le signalement privé de GitHub, dans l'onglet **Security** du dépôt, puis **Report a vulnerability**. Nous accusons réception sous 7 jours. Seule la dernière version publiée reçoit des correctifs.

## Modèle de menace

tack s'exécute sur le serveur avec les droits du compte qui le lance. Il n'ouvre aucun port et ne garde aucun processus entre deux déploiements.

### Pousser sur la branche déployée, c'est exécuter du code sur le serveur

`tack.yml` décrit des commandes shell arbitraires, et tack les exécute : c'est sa raison d'être, comme une CI. Quiconque peut modifier `tack.yml`, un script qu'il appelle ou un `Dockerfile` sur la branche déployée peut donc exécuter du code sur le serveur, au prochain `tack --pull`.

- Protégez la branche déployée : revue obligatoire, pas de push direct.
- Déployez avec un compte dédié (par exemple `deployer`), membre du groupe `tack`, sans autres droits que ceux qu'exigent les étapes.

### Le groupe docker équivaut à root

Un membre du groupe `docker` peut lancer un conteneur qui monte `/` du serveur. Si les étapes utilisent Docker, le compte de déploiement est en pratique root. tack n'ajoute personne au groupe `docker` et ne propose aucune mitigation : c'est une propriété de Docker. Docker en mode rootless réduit ce risque, mais il n'est pas pris en charge officiellement par tack pour l'instant.

### Root refusé par défaut

En root, tack prévient et attend 5 secondes avant de déployer, le temps d'annuler ; `--allow-root` supprime cette attente. `tack door` refuse root sans `--allow-root`. Un compte dédié limite les dégâts d'une étape mal écrite.

### Secrets

- Les secrets vont dans `env_file`, hors du dépôt, avec les droits `0600` ou `0640` (`root:tack`). tack refuse un `env_file` lisible par tous. Il avertit si le fichier est dans le dépôt sans être ignoré par Git.
- Dans `tack.yml`, référencez-les par `${VARIABLE}`. tack avertit quand une URL ou un jeton de notification est écrit en dur.
- Toute valeur de `env_file` d'au moins 6 caractères est remplacée par `***` dans la console, les logs, l'historique et les notifications. **C'est une protection de dernier recours** : une valeur encodée (base64, URL-encodée), découpée ou transformée n'est pas reconnue. N'affichez pas de secrets dans vos étapes.
- Les erreurs réseau des checks et des notifications ne citent jamais l'URL appelée, qui contient souvent un jeton.

### Verrou et historique

Le verrou (`flock`) empêche deux déploiements simultanés du même projet. L'historique, dans `/var/lib/tack` (`root:tack 2770`), est lisible et modifiable par tous les membres du groupe `tack` : ne donnez ce groupe qu'aux comptes qui déploient.

### Qui a déployé

`tack status` et `tack history` affichent `@compte` : le compte Linux, établi par le système. `USER=autre tack deploy` n'y change rien. Si un enregistrement a été réécrit par un autre compte, tack affiche `⚠ fichier écrit par @compte`. Les limites :

- La mention `(ci)` vient de la variable `$CI` : elle est déclarée, pas prouvée. Le compte affiché à côté reste sûr.
- Plusieurs personnes qui partagent un compte, `deployer` par exemple, sont indiscernables. Donnez à la CI un compte à elle.
- Un membre du groupe `tack` peut supprimer un enregistrement, et root peut tout modifier. Pour une preuve durable, envoyez les notifications hors du serveur.

### Checks HTTP

Les checks HTTP ne suivent pas les redirections et ne passent jamais par un proxy. `insecure: true` désactive la vérification TLS ; réservez-le à un service local au certificat auto-signé.

### Webhooks signés

Avec `secret`, chaque webhook porte l'en-tête `X-Tack-Signature: sha256=<HMAC-SHA256 hex du corps>`. Le récepteur doit recalculer la signature sur le corps **brut**, avant tout décodage JSON, et la comparer **en temps constant** :

```go
mac := hmac.New(sha256.New, []byte(secret))
mac.Write(body)
expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
if !hmac.Equal([]byte(expected), []byte(r.Header.Get("X-Tack-Signature"))) {
	http.Error(w, "signature invalide", http.StatusUnauthorized)
	return
}
```

```python
expected = "sha256=" + hmac.new(secret, body, hashlib.sha256).hexdigest()
if not hmac.compare_digest(expected, request.headers["X-Tack-Signature"]):
    abort(401)
```

La signature ne protège pas contre le rejeu. Pour vous en protéger, refusez un `deployment_id` déjà vu pour le même `event`.

### Installation

`tack update` refuse toute version que la clé de publication, inscrite dans le binaire, n'a pas signée. Il vérifie aussi que le binaire reçu annonce la version demandée : une ancienne version signée ne peut pas passer pour une nouvelle. Les redirections hors HTTPS sont refusées. L'interface interroge `github.com` à chaque ouverture, sans rien envoyer sur le serveur ni ses projets ; `TACK_NO_UPDATE_CHECK=1` désactive cette recherche.

`curl -fsSL https://tack.naosis.me/install.sh | sh` fait confiance à `tack.naosis.me` et à GitHub. Le script vérifie la somme SHA-256 des binaires et, si `minisign` est installé, la signature de `SHA256SUMS`. Pour ne faire confiance à aucun des deux, lisez le script et vérifiez sa signature avant de l'exécuter, ou installez à la main : voir le [README](README.md#installation-manuelle).

# Publier une version

Les binaires sont construits et publiés par GoReleaser (`.goreleaser.yaml`) quand un tag `v*` est poussé (`.github/workflows/release.yml`). Ils sont publiés sur GitHub Releases avec `SHA256SUMS`, sa signature `SHA256SUMS.minisig` et `install.sh`.

## Une seule fois : la clé de signature

1. Générez une paire de clés minisign **sans mot de passe** : la CI doit pouvoir signer sans interaction.

   ```sh
   minisign -G -E -W -p tack.pub -s tack.key
   ```

   `-E` impose une clé Ed25519. Sans cette option, minisign 2 crée une clé que les versions 0.x (Ubuntu, Debian, la CI) ne savent pas lire. Avec minisign 0.x, retirez `-E`.

2. Dans GitHub, ouvrez **Settings > Secrets and variables > Actions** et créez le secret `MINISIGN_SECRET_KEY` avec le contenu complet de `tack.key`. Gardez ensuite une copie de `tack.key` hors ligne, puis supprimez-la de la machine.
3. Recopiez la clé publique, c'est-à-dire la seconde ligne de `tack.pub` (elle commence par `RW`), dans `install.sh` :

   ```sh
   MINISIGN_PUBKEY="RW..."
   ```

   Publiez-la aussi dans le README (deux commandes `minisign -Vm`). Tant que `MINISIGN_PUBKEY` est vide, `install.sh` refuse de s'exécuter, et le workflow de publication échoue.

## À chaque version

1. Vérifiez que `make test lint` passe et que la CI de `main` est verte.
2. Taguez et poussez :

   ```sh
   git tag -a v0.1.0 -m "tack 0.1.0"
   git push origin v0.1.0
   ```

3. Le workflow lance les tests, construit les binaires linux/amd64 et linux/arm64, signe `SHA256SUMS`, publie la version et vérifie la signature publiée.
4. Signez `install.sh`, puis publiez les deux fichiers à la racine de `tack.naosis.me`, à côté du site (dépôt `gettack/site`) :

   ```sh
   minisign -S -s tack.key -m install.sh      # produit install.sh.minisig
   ```

5. Contrôlez le résultat sur une machine vierge :

   ```sh
   curl -fsSL https://tack.naosis.me/install.sh | sh -s -- --version 0.1.0
   tack version
   ```

# Publishing a version

The binaries are built and published by GoReleaser (`.goreleaser.yaml`) when a `v*` tag is pushed (`.github/workflows/release.yml`). They are published on GitHub Releases with `SHA256SUMS`, its signature `SHA256SUMS.minisig`, `install.sh` and `install.ps1`.

## Once only: the signing key

1. Generate a minisign key pair **without a password**: CI must be able to sign without interaction.

   ```sh
   minisign -G -E -W -p tack.pub -s tack.key
   ```

   `-E` forces an Ed25519 key. Without this option, minisign 2 creates a key that 0.x versions (Ubuntu, Debian, CI) cannot read. With minisign 0.x, drop `-E`.

2. In GitHub, open **Settings > Secrets and variables > Actions** and create the secret `MINISIGN_SECRET_KEY` with the full content of `tack.key`. Then keep a copy of `tack.key` offline, and delete it from the machine.
3. Copy the public key, meaning the second line of `tack.pub` (it starts with `RW`), into `install.sh`:

   ```sh
   MINISIGN_PUBKEY="RW..."
   ```

   Publish it in the README too (two `minisign -Vm` commands). As long as `MINISIGN_PUBKEY` is empty, `install.sh` refuses to run, and the publishing workflow fails.

## For each version

1. Check that `make test lint` passes **on a Mac** and that CI on `main` is green. CI does not run on macOS at each push, only once a week (`gh workflow run macos.yml` to run it now).
2. Tag and push:

   ```sh
   git tag -a v0.1.0 -m "tack 0.1.0"
   git push origin v0.1.0
   ```

3. The workflow runs the tests, builds the Linux, macOS and Windows binaries (amd64 and arm64), signs `SHA256SUMS`, publishes the version and checks the published signature.
4. Sign `install.sh` and `install.ps1`, then publish the four files at the root of `tack.naosis.me`, next to the site (`gettack/site` repository):

   ```sh
   minisign -S -s tack.key -m install.sh install.ps1    # produces the two .minisig files
   ```

5. Add the version at the top of `content/docs/changelog.md` in `gettack/site`: what changes for the user, and what to check when updating.
6. Run the `published` workflow (`gh workflow run published.yml`): it installs the public version on Linux, macOS and Windows. Then check the result on a clean machine:

   ```sh
   curl -fsSL https://tack.naosis.me/install.sh | sh -s -- --version 0.1.0
   tack version
   ```

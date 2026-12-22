+++
title = "Deployment"
description = "Build static output and publish it to GitHub Pages, Netlify, Cloudflare Pages, or any static host."
weight = 40
template = "page"
+++

Nida writes a static site to the configured `output_dir`, which defaults to `public`.

```bash
nida build --site ./my-site
```

Any static file host can serve the generated files. Run the check in CI to catch template errors, broken `@/` links, and missing local images before publishing.

```bash
nida check --site ./my-site
```

## Signed site releases

> [!NOTE]
> Signed site releases are experimental. The commands and release file formats may change.

Sign a production build so readers can check whether its HTML and assets match a release approved by a publisher they trust.

### 1. Choose a publisher key

Install GnuPG and use a signing-capable OpenPGP key from your existing keyring. Make sure `gpg` and `gpgconf` are on your `PATH`. Run `gpg --list-secret-keys --with-fingerprint` to find its full primary fingerprint.

Nida uses the default keyring in the active GnuPG home, which you can select with `GNUPGHOME`. It skips `gpg.conf` to keep its signing and verification options consistent.

```bash
gpg --armor --export FINGERPRINT > publisher.pub.asc
```

Share the public key and its fingerprint through a channel readers already trust, such as your known source repository or an institutional directory. Keep your GnuPG home outside the site source and output directories.

### 2. Build and deploy

Use your site's production HTTPS URL, including its base path.

```bash
nida build ./my-site --base-url https://example.com/nida/ \
  --sign-key FINGERPRINT
```

GnuPG handles any passphrase prompt. If you use terminal pinentry, set `GPG_TTY` with `export GPG_TTY="$(tty)"` in your shell.

Upload the entire output directory (`./my-site/public` by default).

| File | What's inside |
| --- | --- |
| `trust.html` | Signed information page with the site URL, key fingerprint, and verification instructions |
| `nida-release.json` | Site URL, file list, and each file's size and SHA-256 digest |
| `nida-release.sig` | Detached OpenPGP signature of the manifest |

The build prints the address of the information page, for example `https://example.com/nida/trust.html`. Link to it from your site so visitors can find the instructions.

Keep host minification and content injection disabled for signed files so the host serves the bytes Nida signed.

### 3. Verify

Import the publisher's public key and use the full fingerprint you obtained through a trusted channel to check the deployed files.

```bash
gpg --import publisher.pub.asc
nida verify --key FINGERPRINT https://example.com/nida/
```

To check the output before uploading or require a specific release ID, see the [verify command](@/reference/cli.md#verify).

## GitHub Pages

GitHub Pages works well with Nida because Nida produces plain static output. The recommended setup is to keep source files in the repository and let GitHub Actions publish the generated output as a Pages artifact.

Keep the `.nida-publish.lock` file and `.nida-build-*/` directories out of version control. Commit generated output only if you maintain a generated branch.

## Project Pages base URL

For a repository project site, the published URL usually includes the repository name:

```text
https://OWNER.github.io/REPOSITORY/
```

For Nida's own docs, the docs config uses:

```toml
base_url = "https://melashri.net/nida/"
```

Nida derives `.BasePath` from that URL. In this case, `.BasePath` is `/nida`.

Use `asset` for static files and `.BasePath` for navigation:

```html
<link rel="stylesheet" href="{{ asset "style.css" }}">
<a href="{{ .BasePath }}/guide/">Guide</a>
```

This keeps links working both on GitHub Pages and in local `nida serve` previews.

## Repository settings

In the GitHub repository settings:

1. Open `Settings`.
2. Open `Pages`.
3. Set the source to `GitHub Actions`.

After that, a workflow can upload and deploy the generated site.

## Workflow shape

This example shows a basic Pages build and deployment. Nida's docs add signing and verification in their [repository workflow](https://github.com/MohamedElashri/nida/blob/main/.github/workflows/pages.yml).

The flow is:

```text
main branch source files
        |
        v
GitHub Actions checks out the repository
        |
        v
GitHub Actions sets up Go
        |
        v
Nida builds docs/public
        |
        v
GitHub Pages deploys docs/public as an artifact
```

This example builds the docs from a checkout of the Nida repository.

```yaml
name: pages

on:
  push:
    branches:
      - main
  workflow_dispatch:

permissions:
  contents: read
  pages: write
  id-token: write

concurrency:
  group: pages
  cancel-in-progress: false

jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7.0.1
        with:
          # Full history, so updated_from_git can date every page.
          fetch-depth: 0

      - uses: actions/setup-go@v7.1.0
        with:
          go-version-file: go.mod
          cache: true

      - uses: actions/configure-pages@v6.0.0

      - name: Generate release notes page
        run: go run ./scripts/generate_release_notes.go

      - name: Check documentation site
        run: go run ./cmd/nida check --site ./docs

      - name: Build documentation site
        run: go run ./cmd/nida build --site ./docs

      - uses: actions/upload-pages-artifact@v5.0.0
        with:
          path: docs/public

  deploy:
    runs-on: ubuntu-latest
    needs: build
    environment:
      name: github-pages
      url: ${{ steps.deployment.outputs.page_url }}
    steps:
      - id: deployment
        uses: actions/deploy-pages@v5.0.1
```

For a separate site repository, install Nida in the build job and use the `nida` command directly. The release-notes generator is specific to this documentation site. If your site is at the repository root, use `nida build --site .` and upload `public` or your configured `output_dir`.

> [!NOTE]
> `actions/checkout` fetches a single commit by default. With `updated_from_git = true`, a shallow checkout can give pages the same apparent update date. Set `fetch-depth: 0` as shown above.

## Nida docs signing

The Nida Pages workflow signs the production build on `main`, verifies it before upload, and checks the live docs against the release ID from that build. Signed docs link to `trust.html` in the footer.

Maintainer setup before enabling the workflow on `main`:

1. Use a dedicated OpenPGP signing key that GnuPG can unlock without prompting in CI. In GitHub, create the `docs-signing` environment, restrict deployments to the `main` branch, and set its `NIDA_DOCS_PGP_KEY` secret to the armored private key.
2. Set the `NIDA_DOCS_PGP_FINGERPRINT` repository variable to the full primary fingerprint so both jobs can use it.
3. Add the matching armored public key at `docs/publisher.pub.asc` in the source repository. Supply all three values before the first deployment with OpenPGP signing.

From a trusted checkout of the Nida repository, inspect the public key for its full primary fingerprint, then verify the deployed site.

```bash
gpg --show-keys --with-fingerprint docs/publisher.pub.asc
gpg --import docs/publisher.pub.asc
go run ./cmd/nida verify --key FINGERPRINT https://melashri.net/nida/
```

Local builds, previews, and ordinary CI checks can run without the signing setup.

## Other hosts

Any host that serves files from a directory works. Point it at the output directory and use the same build command.

| Host | Build command | Output directory |
| --- | --- | --- |
| Netlify | `nida build --site .` | `public` |
| Cloudflare Pages | `nida build --site .` | `public` |
| Vercel | `nida build --site .` | `public` |
| Any server | `nida build --site .`, then `rsync -a public/ server:/var/www/site/` | `public` |

Hosts without Nida preinstalled can download a release in the build step with the [install script](@/guide/getting-started.md#install), for example `curl -fsSL https://melashri.net/nida/install.sh | sh && ~/.local/bin/nida build --site .`.

Configure your host to serve the generated `404.html` for missing routes.

## Preview deployments

Preview builds for pull requests usually live at a different URL than production. Override `base_url` for those builds so canonical URLs, feeds, and asset links point at the preview:

```bash
nida build --site . --base-url "$DEPLOY_PRIME_URL/"
```

Use `--output` to write a preview next to the production build without overwriting it:

```bash
nida build --site . --base-url https://example.com/preview/ --output public-preview
```

## Local preview

To preview Nida's docs from this repository, generate the release notes and serve the site together. For your own site, use `nida serve --site ./my-site`.

```bash
make docs-serve
```

If `base_url` contains a path like `/nida/`, Nida serves that path locally too. For the Nida docs site, preview the GitHub Pages shape at:

```text
http://127.0.0.1:1702/nida/
```

This helps catch asset and navigation problems before merging.

## Common mistakes

If CSS loads as HTML, check that template asset links use `asset` when the site is hosted under a project path.

If the deployment succeeds but the site is blank or missing assets, check the artifact path in `actions/upload-pages-artifact`.

If Pages never deploys, check that the repository Pages source is set to `GitHub Actions`.

If canonical URLs are wrong, check `base_url` in `config.toml`.

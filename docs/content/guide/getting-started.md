+++
title = "Getting Started"
description = "Install Nida, create a site, and learn the write, preview, and publish loop."
weight = 10
template = "page"
+++

Nida keeps the publishing loop small: write Markdown, preview it with live reload, and build static files you can host anywhere. This page takes you from installing Nida to a published site in a few minutes.

## Install

{{< tabs >}}
{{< tab "Install script" >}}
On Linux or macOS, the script installs the latest stable release into `$XDG_BIN_HOME` when set, or `$HOME/.local/bin` by default.

```bash
curl -fsSL https://melashri.net/nida/install.sh | sh
```

The script detects your OS and CPU and downloads the matching archive over HTTPS from [GitHub Releases](https://github.com/MohamedElashri/nida/releases). It requires `sha256sum` or `shasum` to verify the archive, then runs the staged binary to check its version before replacing an installation.

Set `NIDA_INSTALL_DIR` to choose another directory or `NIDA_INSTALL_SYSTEM=1` to use `/usr/local/bin` by default. Set `NIDA_VERSION` to the exact tag for a specific release or release candidate.

```bash
curl -fsSL https://melashri.net/nida/install.sh | NIDA_INSTALL_DIR="$HOME/bin" sh
```
{{< /tab >}}
{{< tab "Homebrew" >}}
On macOS or Linux, the Homebrew formula tracks the newest stable release. Older version tags remain available as downloads.

```bash
brew tap MohamedElashri/nida
brew install nida
```
{{< /tab >}}
{{< tab "Go" >}}
Use a Go toolchain that meets the version in Nida's `go.mod` and a supported 64-bit platform such as amd64 or arm64.

```bash
go install github.com/MohamedElashri/nida/cmd/nida@latest
```

Or build from a checkout:

```bash
git clone https://github.com/MohamedElashri/nida.git
cd nida
go build ./cmd/nida
```
{{< /tab >}}
{{< tab "Manual download" >}}
Download an archive for your platform from [GitHub Releases](https://github.com/MohamedElashri/nida/releases). Archives exist for Linux (x86_64, arm64), macOS (Intel, Apple Silicon), and Windows (x86_64):

```bash
TAG=$(curl -fsSL https://api.github.com/repos/MohamedElashri/nida/releases/latest | sed -n 's/.*"tag_name": "\(v[^"]*\)".*/\1/p')
curl -L -o nida.tar.gz "https://github.com/MohamedElashri/nida/releases/download/${TAG}/nida_${TAG#v}_linux_x86_64.tar.gz"
tar -xzf nida.tar.gz
sudo mv nida /usr/local/bin/nida
```
{{< /tab >}}
{{< /tabs >}}

Check that it worked:

```bash
nida version
```

## Create your first site

{{< steps >}}

### Create a site

```bash
nida init ./my-site
```

`nida init` writes a working example into a new or empty directory: a config file, an about page, a few posts with tags, a page bundle, a search page, templates, and a stylesheet.

### Start the dev server

```bash
nida serve --site ./my-site
```

Open `http://127.0.0.1:1702`. The server rebuilds when you save a file and reloads the browser.

### Write a post

In another terminal, create a post from an [archetype](@/reference/cli.md#new):

```bash
nida new --site ./my-site posts/hello-world.md
```

The default archetype adds a title from the file name, a publication timestamp, and `draft = true`. Restart the server with `nida serve --site ./my-site --drafts` to preview the draft. Remove the `draft` line when you are ready to publish.

### Check and build

```bash
nida check --site ./my-site
nida build --site ./my-site
```

`nida check` checks the build without writing output. It reports broken `@/` links, missing local images, template errors, and config typos. `nida build` writes the finished site to `my-site/public/`.

{{< /steps >}}

## What's in a site

```text
my-site/
├── config.toml        site settings
├── content/           Markdown pages, posts, and sections
│   ├── _index.md      the home page
│   ├── posts/
│   └── pages/
├── templates/         Go HTML templates
├── static/            static assets such as CSS, images, and fonts
├── themes/            optional themes
├── data/              optional TOML, JSON, or YAML for templates
├── i18n/              optional translated UI strings
├── archetypes/        optional templates for nida new
└── public/            generated output
```

Only `config.toml`, `content/`, and templates (from `templates/` or a theme) are required.


## Next steps

{{< cards >}}
{{< card title="Configuration" href="@/guide/configuration.md" >}}Set your URL, feeds, permalinks, and Markdown options.{{< /card >}}
{{< card title="Writing content" href="@/guide/writing.md" >}}Summaries, callouts, code blocks, math, diagrams, and shortcodes.{{< /card >}}
{{< card title="Templates" href="@/guide/templates.md" >}}Build page layouts with Go templates and Nida's helpers.{{< /card >}}
{{< card title="Deployment" href="@/guide/deployment.md" >}}Publish to GitHub Pages or any static host.{{< /card >}}
{{< /cards >}}

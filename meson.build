project('nida', meson_version: '>=1.3.0', default_options: ['buildtype=release'])

go = find_program('go')
source = meson.project_source_root()
binary = 'nida'
if host_machine.system() == 'windows'
  binary += '.exe'
endif

python = import('python').find_installation()
profile = get_option('debug') ? 'debug' : 'compact'
build_command = [python, files('scripts/meson-go.py'), go.full_path(), source,
                 '@OUTPUT@', profile]

# Go tracks transitive imports, generated files and embed inputs in its own cache.
custom_target('nida',
  output: binary,
  command: build_command,
  build_always_stale: true,
  install: true,
  install_dir: get_option('bindir'),
)

test('go', go, args: ['test', '-mod=readonly', './...'],
  workdir: source, timeout: 300)

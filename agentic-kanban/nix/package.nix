# The kanban binary with the web UI embedded (go build -tags embed), as
# .goreleaser.yaml and hatch_build.py build it.
{
  lib,
  stdenvNoCC,
  buildGoModule,
  bun,
  installShellFiles,
  version,
}:
let
  fs = lib.fileset;
  root = ../.;

  # bun install, offline-reproducible as a fixed-output derivation: only the
  # manifest and lockfile go in, node_modules comes out. Update outputHash when
  # web/bun.lock changes (build, then copy the "got:" hash from the error).
  webDeps = stdenvNoCC.mkDerivation {
    # A fixed version: the output depends only on the lockfile, so a new
    # commit should not rename the derivation and force a re-download.
    pname = "kanban-web-deps";
    version = "0";
    src = fs.toSource {
      root = ../web;
      fileset = fs.unions [
        ../web/package.json
        ../web/bun.lock
        ../web/bunfig.toml
      ];
    };
    nativeBuildInputs = [ bun ];
    dontConfigure = true;
    buildPhase = ''
      runHook preBuild
      export HOME=$TMPDIR
      # No lifecycle scripts: none are needed to build, and they would make
      # the output depend on more than the lockfile.
      bun install --frozen-lockfile --ignore-scripts --no-progress
      runHook postBuild
    '';
    installPhase = ''
      runHook preInstall
      mkdir -p $out
      cp -R node_modules $out/
      runHook postInstall
    '';
    # A fixed-output derivation may not reference the store, so no
    # patchShebangs; the build step below runs bins through bun anyway.
    dontFixup = true;
    outputHashMode = "recursive";
    outputHashAlgo = "sha256";
    outputHash = "sha256-CYMcRZG66miXEYNY7eSYOzn0pN4zTprakBb7w+fK+Io=";
  };

  web = stdenvNoCC.mkDerivation {
    pname = "kanban-web";
    inherit version;
    src = fs.toSource {
      root = ../web;
      fileset = fs.difference ../web (
        fs.unions [
          (fs.maybeMissing ../web/node_modules)
          (fs.maybeMissing ../web/dist)
          ../web/tests
          (fs.fileFilter (f: f.hasExt "go") ../web)
        ]
      );
    };
    nativeBuildInputs = [ bun ];
    dontConfigure = true;
    buildPhase = ''
      runHook preBuild
      export HOME=$TMPDIR
      cp -R ${webDeps}/node_modules .
      chmod -R u+w node_modules
      # `bun run build` also typechecks; that is a check, run by the
      # web-typecheck pre-commit hook in CI, not a build step.
      bun --bun node_modules/vite/bin/vite.js build
      runHook postBuild
    '';
    installPhase = ''
      runHook preInstall
      cp -R dist $out
      runHook postInstall
    '';
  };
in
buildGoModule {
  pname = "kanban";
  inherit version;

  src = fs.toSource {
    inherit root;
    fileset = fs.unions [
      ../go.mod
      ../go.sum
      ../main.go
      ../cmd
      ../internal
      ../web/static.go
      ../web/static_embed.go
    ];
  };

  # Update when go.sum changes (build, then copy the "got:" hash).
  vendorHash = "sha256-HxS4IR7l7U3IcNJ+duwhE+IeFZSMgGaQiZcbXe3jPvM=";

  subPackages = [ "." ];
  tags = [ "embed" ];
  env.CGO_ENABLED = 0;
  ldflags = [
    "-s"
    "-w"
    "-X github.com/jmelahman/kanban/cmd/server.version=${version}"
  ];

  preBuild = ''
    cp -R ${web} web/dist
  '';

  # The suite drives real git repos, PTYs and sandboxes; run it with
  # `go test ./...` outside the build sandbox instead.
  doCheck = false;

  nativeBuildInputs = [ installShellFiles ];
  postInstall = ''
    $out/bin/kanban man -o $TMPDIR/man
    installManPage $TMPDIR/man/*.1
    installShellCompletion --cmd kanban \
      --bash <($out/bin/kanban completion bash) \
      --zsh <($out/bin/kanban completion zsh) \
      --fish <($out/bin/kanban completion fish)
  '';

  passthru = { inherit web webDeps; };

  meta = {
    description = "Kanban board that runs coding agents in sandboxed git worktrees";
    homepage = "https://github.com/jmelahman/agentic-kanban";
    license = lib.licenses.gpl3Only;
    mainProgram = "kanban";
    platforms = lib.platforms.linux;
  };
}

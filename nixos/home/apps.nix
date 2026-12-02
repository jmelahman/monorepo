{
  lib,
  pkgs,
  mutable,
  ...
}:

let
  toml = pkgs.formats.toml { };
  yaml = pkgs.formats.yaml { };
in
{
  # Neovim itself is installed system-wide (modules/common.nix). The config is
  # Lua, so it's linked as-is: one directory, so devcontainers that
  # bind-mount ~/.config/nvim see real files.
  xdg.configFile."nvim".source = ./files/nvim;
  home.file.".vimrc".source = ./files/vimrc;

  programs.ssh = {
    enable = true;
    package = null; # system OpenSSH
    enableDefaultConfig = false;
    settings."*" = {
      ForwardAgent = false;
      IdentitiesOnly = true;
      # Ask for the key's passphrase once, then keep it in the agent for a while.
      AddKeysToAgent = "4h";
      SetEnv.TERM = "xterm-256color";
    };
  };

  # Kept as a file: htop's per-screen sections (screen:Main=, then .key=)
  # depend on line order, which programs.htop.settings sorts away. htop can't
  # save changes made in its UI; copy them back here.
  xdg.configFile."htop/htoprc".source = ./files/htoprc;

  xdg.configFile."beets/config.yaml".source = yaml.generate "beets-config.yaml" {
    directory = "~/Music";
    library = "~/Music/data/musiclibrary.db";
    import.move = true;
  };

  xdg.configFile."tombi/config.toml".source = toml.generate "tombi-config.toml" {
    format.rules.line-width = 80;
  };

  # kanban devcontainers mount ~/.config/kanban read-write.
  xdg.configFile."kanban".source = mutable "kanban";

  # User-level host aliases (glibc HOSTALIASES, set in .zshrc): <alias> <hostname>
  home.file.".hosts".text = ''
    llama localhost
    kanban localhost
  '';

  # Apps that write their own settings get links into this checkout (see
  # `mutable` in default.nix). pi is linked as a whole
  # directory, which devcontainers bind-mount read-write.
  home.file.".pi/agent".source = mutable "pi-agent";

  # Devcontainers mount all of ~/.claude, where a link into the Nix store
  # would dangle. So settings.json stays an unmanaged file, and the skills
  # (jmelahman/skills, in the monorepo) are relative links made directly,
  # which resolve wherever ~/code is mounted beside ~/.claude.
  home.activation.claudeSkills = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
    run mkdir -p "$HOME/.claude/skills"
    for skill in dependabot improve testing; do
      run ln -sfn "../../code/monorepo/skills/skills/$skill" "$HOME/.claude/skills/$skill"
    done
  '';
}

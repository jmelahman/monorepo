{ ... }:

{
  # Only kitty's integration hooks are guarded by $KITTY_INSTALLATION_DIR, so
  # they're harmless in devcontainers, which mount ~/.zshrc without the Nix
  # store. Completions are set up by hand in files/zsh/zshrc, and fzf's key
  # bindings come from NixOS (programs.fzf.keybindings) via /etc/zshrc.
  programs.zsh = {
    enable = true;
    enableCompletion = false; # compinit runs below, with a once-a-day audit

    history = {
      path = "$HOME/.zsh_history"; # expanded at runtime: devcontainers have another $HOME
      size = 10000;
      save = 10000;
      ignoreAllDups = true;
      ignoreDups = false; # implied by ignoreAllDups
      ignoreSpace = false;
      append = true; # zsh's default; Home Manager's is false
      share = true;
    };

    setOptions = [
      "AUTO_CD" # cd into directories without typing 'cd'
      "CORRECT" # auto-correct commands
      "NO_BEEP"
      "PROMPT_SUBST" # allow command substitution in prompt
    ];

    shellAliases = {
      alert = ''notify-send --urgency=low -i "$([ $? = 0 ] && echo terminal || echo error)" "$(history|tail -n1|sed -e 's/^\s*[0-9]\+\s*//;s/[;&|]\s*alert$//')"'';
      clear = "clear && ZSH_FIRST_PROMPT=1";
      gs = "git status";
      gl = "git log --graph --pretty='%Cred%h%Creset -%C(yellow)%d%Creset %s %Cgreen(%cr) %C(bold blue)<%an>%Creset'";
      gr = "git reset --soft HEAD~1 && git commit --amend --no-edit";
      gg = "git log --graph --oneline --all --decorate";
      gb = "git for-each-ref --sort=-committerdate refs/heads/";
      gt = "git log --no-walk --tags --pretty='%Cred%h%Creset -%C(yellow)%d%Creset %s %Cgreen(%cr) %C(bold blue)<%an>%Creset' --decorate=full";
      grep = "grep --color=auto";
      kc = "kubectl";
      nit = ''git commit -am "nit"'';
      kbdoff = "sudo sys76-kb set -b 0";
      less = "less -R";
      ls = "ls --color=auto";
      ll = "ls -lh";
      rg = "rg --color=always";
      power = "upower -i /org/freedesktop/UPower/devices/battery_BAT0";
      stop = "pkill -STOP";
      resume = "pkill -CONT";
      hostname = "cat /etc/hostname";
      vim = "nvim";
      kitty = "kitty --session ~/.config/kitty/startup-session.conf";
      zwift = "CONTAINER_TOOL='podman' NETWORKING=host zwift";
      fix-monitors = "swaymsg output DP-1 position 0 0 && swaymsg output eDP-1 position 2560 0";
      enable = "swaymsg output eDP-1 enable";
      disable = "swaymsg output eDP-1 disable";
      snip = "slurp | grim -g -";
      snap = ''sleep 2 && swaymsg -t get_tree | jq -r '.. | select(.focused?) | .rect | "\(.x),\(.y) \(.width)x\(.height)"' | grim -g -'';
      lights = "smart-lights";
      awslogin = "aws sso login";
      activate = "source .venv/bin/activate";
    };

    # Exported from .zshrc rather than home.sessionVariables (.zshenv), so
    # devcontainers, which mount only ~/.zshrc, still get them.
    initContent = builtins.readFile ./files/zsh/zshrc;
  };

  home.file.".zsh/completions/_kanban".source = ./files/zsh/_kanban;

  # Per-project tools: a directory's .envrc (e.g. `use flake`) loads its dev
  # shell on `cd`. nix-direnv caches the shell so it isn't re-evaluated each
  # time. The zsh hook is added by hand in files/zsh/zshrc, behind a command
  # check, as the generated one names a store path devcontainers lack.
  programs.direnv = {
    enable = true;
    nix-direnv.enable = true;
    enableZshIntegration = false;
  };
}

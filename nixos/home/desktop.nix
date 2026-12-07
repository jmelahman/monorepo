{ lib, pkgs, ... }:

let
  # Font Awesome glyph by codepoint, e.g. (fa "f240"). Nix strings have no
  # \u escape, and the private-use characters don't survive most editors.
  fa = cp: builtins.fromJSON ''"\u${cp}"'';

  mod = "Mod4";
  workspaces = lib.range 1 10;
  wsKey = n: toString (lib.mod n 10);
  wsBindings = lib.listToAttrs (
    lib.concatMap (n: [
      (lib.nameValuePair "${mod}+${wsKey n}" "workspace number ${toString n}")
      (lib.nameValuePair "${mod}+Shift+${wsKey n}" "move container to workspace number ${toString n}")
    ]) workspaces
  );

  githubNotify = pkgs.writeShellApplication {
    name = "github-notify";
    runtimeInputs = [ pkgs.github-cli ];
    # The $-names are jq variables, not shell ones.
    excludeShellChecks = [ "SC2016" ];
    text = ''
      gh api /notifications --jq '
        [.[].unread] | length as $count |
        {
          text: $count,
          class: (if $count > 0 then "has-unread" else "none" end)
        }'
    '';
  };
in
{
  wayland.windowManager.sway = {
    enable = true;
    package = null; # swayfx, from programs.sway in modules/desktop.nix
    checkConfig = false; # needs the package; and stock sway rejects the swayfx options
    # /etc/sway/config.d/nixos.conf (included below) already starts sway-session.target.
    systemd.enable = false;

    config = {
      modifier = mod;
      # Sway otherwise opens on the first workspace bound in the config, and the
      # sorted bindings put Mod4+0 (workspace 10) first.
      defaultWorkspace = "workspace number 1";
      terminal = "kitty";
      menu = ''env PATH="$HOME/.local/bin:$PATH" wmenu-run'';
      fonts = {
        names = [ "Inter" ];
        size = 10.0;
      };

      output = {
        DP-1.scale = "1.5";
        eDP-1.scale = "2";
      };
      # Without a theme, clients fall back to a tiny built-in cursor.
      seat."*".xcursor_theme = "Adwaita 24";
      input."type:touchpad" = {
        tap = "enabled";
        drag_lock = "disabled";
      };

      focus = {
        followMouse = false;
        wrapping = "yes"; # sway's default; Home Manager's is "no"
        newWindow = "urgent"; # sway's default; Home Manager's is "smart"
      };
      gaps.inner = 8;
      floating.modifier = mod;

      window.commands = [
        {
          criteria.app_id = ".*";
          command = "titlebar_padding 0";
        }
        {
          criteria.app_id = ".*";
          command = "border pixel 1";
        }
        {
          criteria.app_id = "flameshot";
          command = "border pixel 0, floating enable, fullscreen disable, move absolute position 0 0";
        }
      ];

      # Godot: the editor, and games it runs, which carry their own project's name
      assigns."number 2" = [
        { app_id = "(?i)godot"; }
        { class = "(?i)godot"; }
        { class = "OpenCycle"; }
      ];

      colors = {
        focused = {
          border = "#010000";
          background = "#010000";
          text = "#FFFFFF";
          indicator = "#010000";
          childBorder = "#010000";
        };
        unfocused = {
          border = "#2E2E2E";
          background = "#2E2E2E";
          text = "#AAAAAA";
          indicator = "#2E2E2E";
          childBorder = "#2E2E2E";
        };
        urgent = {
          border = "#B22222";
          background = "#B22222";
          text = "#FFFFFF";
          indicator = "#B22222";
          childBorder = "#B22222";
        };
        focusedInactive = {
          border = "#1A1A1A";
          background = "#1A1A1A";
          text = "#DDDDDD";
          indicator = "#1A1A1A";
          childBorder = "#1A1A1A";
        };
      };

      bars = [
        {
          command = "waybar";
          fonts = {
            names = [ "Font Awesome 7 Free Solid" ];
            size = 10.0;
          };
        }
      ];

      startup = [
        # -p: pause the video while a fullscreen/maximized window covers it
        # hwdec=vaapi: decode on the GPU (video must be yuv420p, not yuv444p)
        # profile=fast: cheap bilinear scaling instead of lanczos, fine for a wallpaper
        { command = ''mpvpaper -f -p -o "no-audio loop hwdec=vaapi profile=fast really-quiet" '*' ${./files/divoom.mp4}''; }
        { command = "swayidle -w timeout 300 'swaylock -f -c 000000'"; }
      ];

      keybindings = wsBindings // {
        "${mod}+Return" = "exec kitty";
        "${mod}+Shift+q" = "kill";
        "${mod}+d" = ''exec env PATH="$HOME/.local/bin:$PATH" wmenu-run'';
        "${mod}+Shift+c" = "reload";
        "${mod}+Shift+e" = "exec swaynag -t warning -m 'You pressed the exit shortcut. Do you really want to exit sway? This will end your Wayland session.' -B 'Yes, exit sway' 'swaymsg exit'";
        "Ctrl+Alt+Delete" = "exec swaylock -f -c 000000";

        "${mod}+h" = "focus left";
        "${mod}+j" = "focus down";
        "${mod}+k" = "focus up";
        "${mod}+l" = "focus right";
        "${mod}+Left" = "focus left";
        "${mod}+Down" = "focus down";
        "${mod}+Up" = "focus up";
        "${mod}+Right" = "focus right";

        "${mod}+Shift+h" = "move left";
        "${mod}+Shift+j" = "move down";
        "${mod}+Shift+k" = "move up";
        "${mod}+Shift+l" = "move right";
        "${mod}+Shift+Left" = "move left";
        "${mod}+Shift+Down" = "move down";
        "${mod}+Shift+Up" = "move up";
        "${mod}+Shift+Right" = "move right";

        "${mod}+b" = "splith";
        "${mod}+v" = "splitv";
        "${mod}+s" = "layout stacking";
        "${mod}+w" = "layout tabbed";
        "${mod}+e" = "layout toggle split";
        "${mod}+f" = "fullscreen";
        "${mod}+g" = "floating toggle";
        "${mod}+space" = "focus mode_toggle";
        "${mod}+a" = "focus parent";

        "${mod}+Shift+minus" = "move scratchpad";
        "${mod}+minus" = "scratchpad show";

        "${mod}+r" = "mode resize";

        "--locked XF86AudioMute" = "exec pactl set-sink-mute @DEFAULT_SINK@ toggle";
        "--locked XF86AudioLowerVolume" = "exec pactl set-sink-volume @DEFAULT_SINK@ -5%";
        "--locked XF86AudioRaiseVolume" = "exec pactl set-sink-volume @DEFAULT_SINK@ +5%";
        "--locked XF86AudioMicMute" = "exec pactl set-source-mute @DEFAULT_SOURCE@ toggle";
        "--locked XF86MonBrightnessDown" = "exec brightnessctl set 5%-";
        "--locked XF86MonBrightnessUp" = "exec brightnessctl set 5%+";
        "Print" = "exec grim";
      };

      modes.resize = {
        h = "resize shrink width 10px";
        j = "resize grow height 10px";
        k = "resize shrink height 10px";
        l = "resize grow width 10px";
        Left = "resize shrink width 10px";
        Down = "resize grow height 10px";
        Up = "resize shrink height 10px";
        Right = "resize grow width 10px";
        Return = "mode default";
        Escape = "mode default";
      };
    };

    extraConfig = ''
      # swayfx
      blur enable
      blur_xray enable
      corner_radius 8
      layer_effects "panel" blur enable

      include /etc/sway/config.d/*
    '';
  };

  programs.waybar = {
    enable = true;
    settings.mainBar = {
      height = 24;
      spacing = 12;
      modules-left = [ "sway/workspaces" ];
      modules-center = [ "clock" ];
      modules-right = [
        "idle_inhibitor"
        "custom/github"
        "cpu"
        "memory"
        "pulseaudio"
        "network"
        "custom/pia"
        "power-profiles-daemon"
        "battery"
        "tray"
        "custom/power"
      ];

      idle_inhibitor = {
        format = "{icon}";
        format-icons = {
          activated = fa "f06e";
          deactivated = fa "f070";
        };
      };
      tray.spacing = 12;
      clock = {
        tooltip-format = "<big>{:%Y %B}</big>\n<tt><small>{calendar}</small></tt>";
        format = "{:%H:%M:%S}";
        format-alt = "{:%H:%M:%S UTC}";
        interval = 1;
        timezones = [
          ""
          "UTC"
        ];
        actions.on-click = "tz_up";
      };
      cpu = {
        format = "{usage}% ${fa "f2db"}";
        tooltip = false;
      };
      memory = {
        format = "{}% ${fa "f0c9"}";
        tooltip = false;
      };
      battery = {
        states = {
          warning = 30;
          critical = 15;
        };
        format = "{capacity}% {icon}";
        format-full = "{capacity}% {icon}";
        format-charging = "{capacity}% ${fa "f5e7"}";
        format-plugged = "{capacity}% ${fa "f1e6"}";
        format-alt = "{time} {icon}";
        format-icons = map fa [
          "f244"
          "f243"
          "f242"
          "f241"
          "f240"
        ];
      };
      power-profiles-daemon = {
        format = "{icon}";
        tooltip-format = "Power profile: {profile}\nDriver: {driver}";
        tooltip = true;
        format-icons = {
          default = fa "f0e7";
          performance = fa "f0e7";
          balanced = fa "f24e";
          power-saver = fa "f06c";
        };
      };
      network = {
        format-wifi = "{essid} ({signalStrength}%) ${fa "f1eb"}";
        format-ethernet = "192.168.1.0/{cidr} ${fa "f796"}";
        tooltip-format = "{ifname} via {gwaddr} ${fa "f796"}";
        format-linked = "{ifname} (No IP) ${fa "f796"}";
        format-disconnected = "Disconnected ⚠";
        format-alt = "{ifname}: {ipaddr}/{cidr}";
      };
      pulseaudio = {
        format = "{volume}% {icon}   {format_source}";
        format-bluetooth = "{volume}% {icon} ${fa "f294"}   {format_source}";
        format-bluetooth-muted = "${fa "f6a9"} {icon} ${fa "f294"}   {format_source}";
        format-muted = "${fa "f6a9"}   {format_source}";
        format-source = "{volume}% ${fa "f130"}";
        format-source-muted = fa "f131";
        format-icons = {
          headphone = fa "f025";
          hands-free = fa "f590";
          headset = fa "f590";
          phone = fa "f095";
          portable = fa "f095";
          car = fa "f1b9";
          default = map fa [
            "f026"
            "f027"
            "f028"
          ];
        };
        on-click = "pavucontrol";
      };
      "custom/github" = {
        format = "${fa "f09b"} {text}";
        exec = lib.getExe githubNotify;
        interval = 60;
        return-type = "json";
        tooltip = false;
        on-click = "xdg-open https://github.com/notifications";
      };
      # Private Internet Access (modules/pia). `pia` signals RTMIN+9 on changes.
      "custom/pia" = {
        format = "{text} {icon}";
        format-icons = {
          connected = fa "f023"; # lock
          connecting = fa "f110"; # spinner
          disconnected = fa "f3c1"; # lock-open
        };
        exec = "pia waybar";
        return-type = "json";
        interval = 10;
        signal = 9;
        on-click = "pia toggle";
        on-click-right = "pia pick";
      };
      "custom/power" = {
        format = fa "f011";
        tooltip = false;
        menu = "on-click";
        menu-file = "${./files/waybar/power_menu.xml}";
        menu-actions = {
          shutdown = "shutdown";
          reboot = "reboot";
          suspend = "systemctl suspend";
          hibernate = "systemctl hibernate";
        };
      };
    };
    style = ''
      * {
          font-family: "Inter", "Font Awesome 7 Free", "Font Awesome 7 Brands", "Noto Color Emoji", sans-serif;
      }

      #waybar {
          background: rgba(12, 12, 12, 0.70);
          box-shadow: none;
          color: #ddd;
      }

      .modules-right {
          margin-right: 10px;
      }

      #custom-pia.disconnected {
          color: #777;
      }
    '';
  };

  programs.kitty = {
    enable = true;
    package = null; # installed system-wide
    shellIntegration.enableZshIntegration = true;
    settings = {
      background_opacity = "0.7";
      foreground = "#F00";
      cursor = "#F00";

      font_family = "family='JetBrains Mono' postscript_name=JetBrainsMono-Regular";
      bold_font = "auto";
      italic_font = "auto";
      bold_italic_font = "auto";
      font_size = "11.0";
      cursor_beam_thickness = "11.0";

      enable_audio_bell = false;
      hide_window_decorations = true;

      tab_bar_style = "powerline";
      tab_powerline_style = "slanted";
      active_border_color = "#F00";
      active_tab_foreground = "#F00";
      active_tab_background = "#111";
      active_tab_font_style = "bold-italic";
      inactive_border_color = "#000";
      inactive_tab_foreground = "#444";
      inactive_tab_background = "#000";
      inactive_tab_font_style = "italic";

      scrollback_lines = 20000;
    };
    keybindings = {
      "ctrl+f" = ''launch --type=overlay --stdin-source=@screen_scrollback /bin/sh -c "${lib.getExe pkgs.fzf} --no-sort --no-mouse --exact -i --tac | kitty +kitten clipboard"'';
      "ctrl+shift+f" = "search_scrollback";
      "ctrl+shift+t" = "launch --type=tab --cwd=current";
      "ctrl+shift+n" = "launch --cwd=current";
      "ctrl+page_down" = "next_tab";
      "ctrl+shift+page_down" = "move_tab_forward";
      "ctrl+page_up" = "previous_tab";
      "ctrl+shift+page_up" = "move_tab_backward";
      "shift+page_up" = "scroll_page_up";
      "shift+page_down" = "scroll_page_down";
      "ctrl+shift+left" = "neighboring_window left";
      "ctrl+shift+right" = "neighboring_window right";
      "ctrl+shift+up" = "neighboring_window up";
      "ctrl+shift+down" = "neighboring_window down";
      "ctrl+shift+alt+left" = "resize_window narrower";
      "ctrl+shift+alt+right" = "resize_window wider";
      "ctrl+shift+alt+up" = "resize_window taller";
      "ctrl+shift+alt+down" = "resize_window shorter";
    };
  };

  programs.firefox = {
    enable = true;
    package = null; # installed system-wide
    # Keep the existing profile where it is, rather than the XDG location that
    # newer Home Manager defaults to.
    configPath = ".mozilla/firefox";
    profiles.default = {
      id = 0;
      path = "jamison.default";
      isDefault = true;
      settings = {
        # Honor userChrome.css
        "toolkit.legacyUserProfileCustomizations.stylesheets" = true;
        # Disable the title bar
        "browser.tabs.inTitlebar" = 2;
      };
      userChrome = builtins.readFile ./files/firefox/jamison.default/userChrome.css;
    };
  };
  # A profile that is nothing but 5 Wild in a window, launched by path rather
  # than listed in profiles.ini, so plain `firefox` keeps opening the default.
  home.file.".mozilla/firefox/5-wild/user.js".source = ./files/firefox/5-wild/user.js;
  home.file.".mozilla/firefox/5-wild/chrome/userChrome.css".source =
    ./files/firefox/5-wild/userChrome.css;

  xdg.mimeApps = {
    enable = true;
    defaultApplications = {
      "text/html" = "firefox.desktop";
      "x-scheme-handler/http" = "firefox.desktop";
      "x-scheme-handler/https" = "firefox.desktop";
      "x-scheme-handler/about" = "firefox.desktop";
      "x-scheme-handler/unknown" = "firefox.desktop";
      "image/jpeg" = "firefox.desktop";
      "image/png" = "firefox.desktop";
      "video/mp4" = "firefox.desktop";
      "application/pdf" = "firefox.desktop";
      "x-scheme-handler/slack" = "slack.desktop";
      "x-scheme-handler/nxm" = "io.github.limo_app.limo.desktop";
      "x-scheme-handler/claude-cli" = "claude-code-url-handler.desktop";
    };
    associations.added = {
      "image/jpeg" = "firefox.desktop";
      "image/png" = "firefox.desktop";
      "video/mp4" = "firefox.desktop";
      "audio/mp4" = "firefox.desktop";
      "application/pdf" = "firefox.desktop";
    };
  };

  xdg.userDirs = {
    enable = true;
    desktop = "$HOME/Desktop";
    download = "$HOME/Downloads";
    documents = "$HOME/Documents";
    pictures = "$HOME/Pictures";
    templates = "$HOME";
    publicShare = "$HOME";
    music = "$HOME";
    videos = "$HOME";
    extraConfig.PROJECTS = "$HOME/Projects";
  };

  # Custom GTK3 theme, selectable by name "jtk".
  home.file.".themes/jtk/gtk-3.0/gtk.css".source = ./files/gtk/gtk.css;
}

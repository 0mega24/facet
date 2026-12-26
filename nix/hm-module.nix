self:
{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.programs.facet;
  toml = pkgs.formats.toml { };
  file = toml.generate "facet-config.toml" cfg.settings;
in
{
  options.programs.facet = {
    enable = lib.mkEnableOption "facet, pages of keys on a Stream Deck";

    package = lib.mkOption {
      type = lib.types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.default;
      defaultText = lib.literalExpression "facet.packages.\${system}.default";
      description = "The facet package.";
    };

    settings = lib.mkOption {
      inherit (toml) type;
      default = { };
      example = lib.literalExpression ''
        {
          pages.home.rows = [ [ "@music" "@sound" ] [ "lock" ] ];
          keys.lock = {
            icon = "lock";
            label = "Lock";
            press = "run loginctl lock-session";
          };
        }
      '';
      description = "Written to $XDG_CONFIG_HOME/facet/config.toml. The build checks it.";
    };

    plugins = lib.mkOption {
      type = lib.types.attrsOf lib.types.path;
      default = { };
      description = "Folders with a facet.toml, by name.";
    };

    path = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [
        "/etc/profiles/per-user/%u/bin"
        "%h/.nix-profile/bin"
        "/run/current-system/sw/bin"
      ];
      description = "Where the programs of the keys are.";
    };
  };

  config = lib.mkIf cfg.enable {
    home.packages = [ cfg.package ];

    xdg.configFile = {
      # A fault in a page stops the build, not the deck.
      "facet/config.toml".source = pkgs.runCommandLocal "facet-config.toml" { } ''
        mkdir plugins
        ${lib.concatStrings (
          lib.mapAttrsToList (name: folder: ''
            ln -s ${folder} plugins/${name}
          '') cfg.plugins
        )}
        cp ${file} config.toml
        ${lib.getExe cfg.package} check -c config.toml
        cp config.toml $out
      '';
    }
    // lib.mapAttrs' (
      name: folder: lib.nameValuePair "facet/plugins/${name}" { source = folder; }
    ) cfg.plugins;

    systemd.user.services.facet = {
      Unit = {
        Description = "Stream Deck";
        PartOf = [ "graphical-session.target" ];
        After = [ "graphical-session.target" ];
        StartLimitIntervalSec = 0;
      };
      Service = {
        ExecStart = lib.getExe cfg.package;
        Environment = [ "PATH=${lib.concatStringsSep ":" cfg.path}" ];
        Restart = "always";
        RestartSec = 5;
        # A game that a key started stays when facet restarts.
        KillMode = "process";
      };
      Install.WantedBy = [ "graphical-session.target" ];
    };
  };
}

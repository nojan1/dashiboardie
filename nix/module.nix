# NixOS module for dashiboardie. Import it via the flake's
# nixosModules.default; the package defaults to the flake's own build.
{ defaultPackage }:
{
  config,
  lib,
  pkgs,
  ...
}:

let
  cfg = config.services.dashiboardie;

  # Units from both options, each as "name" or "name=url" for -systemd-units.
  unitSpecs = map (u: if cfg.systemdUnitUrls ? ${u} then "${u}=${cfg.systemdUnitUrls.${u}}" else u) (
    lib.unique (cfg.systemdUnits ++ lib.attrNames cfg.systemdUnitUrls)
  );

  wolSpecs = lib.mapAttrsToList (name: target: "${name}=${target}") cfg.wakeOnLan;
in
{
  options.services.dashiboardie = {
    enable = lib.mkEnableOption "dashiboardie service dashboard";

    package = lib.mkOption {
      type = lib.types.package;
      default = defaultPackage pkgs;
      defaultText = lib.literalExpression "dashiboardie.packages.\${system}.default";
      description = "The dashiboardie package to use.";
    };

    listenAddress = lib.mkOption {
      type = lib.types.str;
      default = "127.0.0.1:8080";
      description = ''
        Address to listen on. There is no authentication, so keep this on
        localhost and put an access-controlled reverse proxy in front.
      '';
    };

    systemdUnits = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      example = [
        "nginx"
        "postgresql.service"
      ];
      description = ''
        systemd units to show and control. Units not listed here are never
        touched. A name without a suffix gets `.service` added.
      '';
    };

    systemdUnitUrls = lib.mkOption {
      type = lib.types.attrsOf lib.types.str;
      default = { };
      example = {
        jellyfin = "https://jellyfin.example.com";
      };
      description = ''
        Links shown for systemd units, keyed by unit name as written in
        `systemdUnits`. Units listed here are shown even if they are missing
        from `systemdUnits`.
      '';
    };

    systemdTimers = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      example = [
        "restic-backups-daily"
        "nix-gc"
      ];
      description = ''
        systemd timers to show with their last run, its result and the next
        run. A name without a suffix gets `.timer` added. Logs can be read
        for these timers and the services they trigger.
      '';
    };

    updateCheckInterval = lib.mkOption {
      type = lib.types.str;
      default = "6h";
      example = "1h";
      description = ''
        How often to check registries for newer images of podman containers
        and Quadlets (`podman auto-update --dry-run`), as a Go duration.
        Only containers with an auto-update policy are checked (for
        Quadlets, `AutoUpdate=registry`). `"0"` disables the periodic
        check; the dashboard can still check on demand.
      '';
    };

    wakeOnLan = lib.mkOption {
      type = lib.types.attrsOf lib.types.str;
      default = { };
      example = {
        nas = "aa:bb:cc:dd:ee:ff";
        desktop = "11:22:33:44:55:66@192.168.1.255";
      };
      description = ''
        Hosts that can be woken with a Wake-on-LAN magic packet from a
        collapsed section of the dashboard. Each value is a MAC address,
        optionally followed by `@address[:port]` to send to a specific
        broadcast address instead of 255.255.255.255:9.
      '';
    };

    commands = lib.mkOption {
      type = lib.types.listOf (
        lib.types.enum [
          "reset-failed"
          "reboot"
          "poweroff"
        ]
      );
      default = [ "reset-failed" ];
      example = [
        "reset-failed"
        "reboot"
        "poweroff"
      ];
      description = ''
        Host commands offered in the dashboard's collapsed command palette.
        There is no authentication, so anyone the reverse proxy lets in can
        run them; that is why `reboot` and `poweroff` have to be turned on
        here. An empty list hides the palette.
      '';
    };

    podman = lib.mkOption {
      type = lib.types.bool;
      default = config.virtualisation.podman.enable;
      defaultText = lib.literalExpression "config.virtualisation.podman.enable";
      description = "Show rootful podman containers and Quadlets.";
    };

    incus = lib.mkOption {
      type = lib.types.bool;
      default = config.virtualisation.incus.enable;
      defaultText = lib.literalExpression "config.virtualisation.incus.enable";
      description = "Show incus instances.";
    };

    extraArgs = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = "Extra command-line arguments.";
    };
  };

  config = lib.mkIf cfg.enable {
    assertions = [
      {
        assertion = lib.all (s: !(lib.hasInfix "," s)) (unitSpecs ++ cfg.systemdTimers);
        message = "services.dashiboardie: systemd unit and timer names and URLs must not contain commas.";
      }
      {
        assertion =
          lib.all (n: !(lib.hasInfix "," n) && !(lib.hasInfix "=" n)) (lib.attrNames cfg.wakeOnLan)
          && lib.all (t: !(lib.hasInfix "," t)) (lib.attrValues cfg.wakeOnLan);
        message = "services.dashiboardie.wakeOnLan: host names must not contain commas or \"=\", and addresses no commas.";
      }
    ];

    systemd.services.dashiboardie = {
      description = "dashiboardie service dashboard";
      wantedBy = [ "multi-user.target" ];
      after = [ "network.target" ];

      # Providers are enabled based on which CLIs are on PATH.
      path = [
        config.systemd.package
      ]
      ++ lib.optional cfg.podman config.virtualisation.podman.package
      ++ lib.optional cfg.incus config.virtualisation.incus.package;

      serviceConfig = {
        ExecStart = lib.escapeShellArgs (
          [
            (lib.getExe cfg.package)
            "-addr"
            cfg.listenAddress
          ]
          ++ lib.optionals (unitSpecs != [ ]) [
            "-systemd-units"
            (lib.concatStringsSep "," unitSpecs)
          ]
          ++ lib.optionals (cfg.systemdTimers != [ ]) [
            "-systemd-timers"
            (lib.concatStringsSep "," cfg.systemdTimers)
          ]
          ++ lib.optionals (wolSpecs != [ ]) [
            "-wol-hosts"
            (lib.concatStringsSep "," wolSpecs)
          ]
          ++ [
            "-update-check-interval"
            cfg.updateCheckInterval
            "-commands"
            (lib.concatStringsSep "," cfg.commands)
          ]
          ++ cfg.extraArgs
        );
        # Runs as root: starting/stopping system units, rootful podman and
        # incus all require it.
        Restart = "on-failure";
        NoNewPrivileges = true;
        # No ProtectHome/PrivateTmp: they give the service its own mount
        # namespace, which would hide or change the filesystems the host
        # resource overview reports.
      };
    };
  };
}

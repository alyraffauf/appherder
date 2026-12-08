self: {
  config,
  lib,
  pkgs,
  ...
}: let
  cfg = config.programs.appherder;
  serviceCfg = config.services.appherder;
  toml = pkgs.formats.toml {};

  optionalString = description:
    lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      inherit description;
    };

  appSources =
    lib.mapAttrs
    (_: app: lib.filterAttrs (_: v: v != null) app.source)
    (lib.filterAttrs (_: app: app.source != null) cfg.apps);

  appEnv =
    lib.mapAttrs
    (_: app: app.env)
    (lib.filterAttrs (_: app: app.env != {}) cfg.apps);

  ensuredApps = builtins.attrNames appSources;

  requiredSourceFields = {
    github = ["owner" "repo" "pattern"];
    gitlab = ["project" "pattern"];
    json = ["url"];
    static = ["url"];
    zsync = ["url"];
  };

  appNameAssertions =
    lib.mapAttrsToList (name: _: {
      assertion = builtins.match "[a-z0-9_][a-z0-9_.]*" name != null;
      message = "programs.appherder.apps.${name}: app name must match [a-z0-9_][a-z0-9_.]*";
    })
    cfg.apps;

  sourceAssertions =
    lib.mapAttrsToList (name: src: let
      required = requiredSourceFields.${src.type};
      missing = builtins.filter (field: !(src ? ${field}) || src.${field} == "") required;
    in {
      assertion = missing == [];
      message = "programs.appherder.apps.${name}.source (${src.type}) requires non-empty: ${lib.concatStringsSep ", " missing}";
    })
    appSources;

  mergedSources = (cfg.settings.sources or {}) // appSources;
  mergedEnv = lib.recursiveUpdate (cfg.settings.env or {}) appEnv;

  appherderConfig =
    cfg.settings
    // {
      appimages_dir = cfg.appImagesDirectory;
      bin_dir = cfg.binDirectory;
      max_saved_versions = cfg.maxSavedVersions;
    }
    // lib.optionalAttrs (mergedSources != {}) {sources = mergedSources;}
    // lib.optionalAttrs (mergedEnv != {}) {env = mergedEnv;};

  configFile = toml.generate "appherder-config.toml" appherderConfig;
  executable = lib.getExe cfg.package;
  serviceWriteDirectories = [
    cfg.appImagesDirectory
    "${config.xdg.dataHome}/applications"
    cfg.binDirectory
  ];
in {
  options.programs.appherder = {
    enable = lib.mkEnableOption "AppHerder AppImage manager";

    package = lib.mkPackageOption self.packages.${pkgs.stdenv.hostPlatform.system} "appherder" {};

    appImagesDirectory = lib.mkOption {
      type = lib.types.str;
      default = "${config.home.homeDirectory}/AppImages";
      defaultText = lib.literalExpression ''"\${config.home.homeDirectory}/AppImages"'';
      description = "Directory that AppHerder manages as the AppImage source of truth.";
    };

    binDirectory = lib.mkOption {
      type = lib.types.str;
      default = "${config.home.homeDirectory}/.local/bin";
      defaultText = lib.literalExpression ''"\${config.home.homeDirectory}/.local/bin"'';
      description = "Directory where AppHerder creates command symlinks.";
    };

    maxSavedVersions = lib.mkOption {
      type = lib.types.ints.positive;
      default = 3;
      description = "Number of old AppImage versions to keep for rollback.";
    };

    apps = lib.mkOption {
      type = lib.types.attrsOf (lib.types.submodule {
        options = {
          source = lib.mkOption {
            type = lib.types.nullOr (lib.types.submodule {
              options = {
                type = lib.mkOption {
                  type = lib.types.enum ["github" "gitlab" "json" "static" "zsync"];
                  description = "Update and install source type.";
                };
                owner = optionalString "GitHub repository owner (for `github` sources).";
                repo = optionalString "GitHub repository name (for `github` sources).";
                host = optionalString "GitLab hostname (for `gitlab` sources; defaults to `gitlab.com`).";
                project = optionalString "GitLab project path (for `gitlab` sources, e.g. `group/project`).";
                tag = optionalString "Release tag for `github` or `gitlab` sources (defaults to `latest`).";
                pattern = optionalString "Glob pattern matching the release asset filename.";
                url = optionalString "Direct AppImage URL, zsync URL, or JSON feed URL (for `static`, `zsync`, and `json` sources).";
                version_key = optionalString "Dot-separated path to the version field (for `json` sources; defaults to `version`).";
                url_key = optionalString "Dot-separated path to the AppImage URL field (for `json` sources; defaults to `downloadUrl`).";
                sha256_key = optionalString "Dot-separated path to the SHA-256 field (for `json` sources). When unset, freshness uses Last-Modified, then Content-Length.";
              };
            });
            default = null;
            description = "Source used to install the AppImage when missing and check for updates.";
          };

          env = lib.mkOption {
            type = lib.types.attrsOf lib.types.str;
            default = {};
            description = "Per-app environment variable overrides applied to desktop launchers and GUI launch.";
          };
        };
      });
      default = {};
      description = ''
        Declarative AppImages managed by AppHerder (requires
        `programs.appherder.enable = true`). Attribute names must match the
        installed AppImage name without `.appimage`. Entries with `source` are
        written to `[sources.<name>]` (replacing any matching entry in
        `settings.sources`) and installed automatically when missing via
        `appherder-ensure.service`. Entries with `env` are written to
        `[env.<name>]`; enable `services.appherder.enable` or run
        `appherder sync` to refresh existing launchers after `env` edits.
      '';
    };

    settings = lib.mkOption {
      inherit (toml) type;
      default = {};
      description = ''
        Additional values for {file}`$XDG_CONFIG_HOME/appherder/config.toml`.
        Use this option to define source overrides (`sources.<app>`) and
        per-app environment variable overrides (`env.<app>`). The typed
        directory, version, and `apps` options take precedence over values in
        this attribute set.
      '';
    };
  };

  options.services.appherder = {
    enable = lib.mkEnableOption "automatic AppHerder sync";

    upgrade = {
      enable = lib.mkEnableOption "automatic AppHerder upgrades";

      interval = lib.mkOption {
        type = lib.types.str;
        default = "24h";
        description = "systemd time span between automatic upgrade runs.";
      };
    };
  };

  config = lib.mkMerge [
    (lib.mkIf cfg.enable {
      assertions =
        [
          {
            assertion = pkgs.stdenv.hostPlatform.isLinux;
            message = "programs.appherder is supported only on Linux";
          }
        ]
        ++ appNameAssertions
        ++ sourceAssertions;

      home.packages = [cfg.package];

      xdg.configFile."appherder/config.toml".source = configFile;

      home.activation.appherderDirectories = lib.hm.dag.entryAfter ["writeBoundary"] ''
        run mkdir -p $VERBOSE_ARG -- ${lib.escapeShellArgs serviceWriteDirectories}
      '';

      systemd.user.services = lib.optionalAttrs (ensuredApps != []) {
        appherder-ensure = {
          Unit = {
            Description = "Install missing declarative AppHerder AppImages";
            X-Restart-Triggers = [configFile];
          };
          Service = {
            Type = "exec";
            RemainAfterExit = true;
            ExecStart = "${executable} ensure -- ${lib.escapeShellArgs ensuredApps}";
          };
          Install.WantedBy = ["default.target"];
        };
      };
    })

    (lib.mkIf (serviceCfg.enable || serviceCfg.upgrade.enable) {
      programs.appherder.enable = lib.mkDefault true;

      systemd.user.services =
        lib.optionalAttrs serviceCfg.enable {
          appherder-sync = {
            Unit = {
              Description = "Reconcile AppImages with installed applications";
              X-Restart-Triggers = [cfg.package configFile];
            };
            Service = {
              Type = "oneshot";
              ExecStart = "${executable} sync";
            };
          };
        }
        // lib.optionalAttrs serviceCfg.upgrade.enable {
          appherder-upgrade = {
            Unit = {
              Description = "Download and install available AppImage updates";
              X-Restart-Triggers = [cfg.package configFile];
            };
            Service = {
              Type = "oneshot";
              ExecStart = "${executable} upgrade";
            };
          };
        };

      systemd.user.paths = lib.optionalAttrs serviceCfg.enable {
        appherder-sync = {
          Unit.Description = "Watch AppImages for AppHerder sync";
          Path = {
            PathChanged = cfg.appImagesDirectory;
            Unit = "appherder-sync.service";
          };
          Install.WantedBy = ["default.target"];
        };
      };

      systemd.user.timers = lib.optionalAttrs serviceCfg.upgrade.enable {
        appherder-upgrade = {
          Unit.Description = "Check for AppImage updates";
          Timer = {
            OnBootSec = "5min";
            OnUnitActiveSec = serviceCfg.upgrade.interval;
            Persistent = true;
            Unit = "appherder-upgrade.service";
          };
          Install.WantedBy = ["timers.target"];
        };
      };
    })
  ];
}

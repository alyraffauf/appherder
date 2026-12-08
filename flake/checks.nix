{inputs, ...}: {
  perSystem = {
    lib,
    pkgs,
    ...
  }: let
    makeConfiguration = module:
      inputs.home-manager.lib.homeManagerConfiguration {
        inherit pkgs;
        modules = [
          inputs.self.homeModules.default
          {
            home = {
              username = "appherder-test";
              homeDirectory = "/home/appherder-test";
              stateVersion = "26.05";
            };
          }
          module
        ];
      };

    programOnly = makeConfiguration {
      programs.appherder.enable = true;
    };

    syncOnly = makeConfiguration {
      services.appherder.enable = true;
    };

    upgradeOnly = makeConfiguration {
      services.appherder.upgrade.enable = true;
    };

    withApps = makeConfiguration {
      programs.appherder = {
        enable = true;
        apps = {
          example = {
            source = {
              type = "static";
              url = "https://example.com/Example.AppImage";
            };
            env.EXAMPLE_HOME = "/home/appherder-test/.example";
          };
          json_app = {
            source = {
              type = "json";
              url = "https://example.com/latest.json";
              version_key = "version";
              url_key = "downloadUrl";
              sha256_key = "sha256";
            };
          };
          env_only = {
            env.FOO = "bar";
          };
        };
      };
    };
  in {
    checks = lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
      home-manager-module = pkgs.runCommand "appherder-home-manager-module" {} ''
        test -f ${programOnly.activationPackage}/home-files/.config/appherder/config.toml
        test ! -e ${programOnly.activationPackage}/home-files/.config/systemd/user/appherder-sync.service
        test ! -e ${programOnly.activationPackage}/home-files/.config/systemd/user/appherder-upgrade.service
        test ! -e ${programOnly.activationPackage}/home-files/.config/systemd/user/appherder-ensure.service

        test -f ${syncOnly.activationPackage}/home-files/.config/systemd/user/appherder-sync.service
        test -f ${syncOnly.activationPackage}/home-files/.config/systemd/user/appherder-sync.path
        test ! -e ${syncOnly.activationPackage}/home-files/.config/systemd/user/appherder-upgrade.timer

        test -f ${upgradeOnly.activationPackage}/home-files/.config/systemd/user/appherder-upgrade.service
        test -f ${upgradeOnly.activationPackage}/home-files/.config/systemd/user/appherder-upgrade.timer
        test ! -e ${upgradeOnly.activationPackage}/home-files/.config/systemd/user/appherder-sync.path

        ensureUnit=${withApps.activationPackage}/home-files/.config/systemd/user/appherder-ensure.service
        grep -qxE '^ExecStart=.* ensure -- example json_app$' "$ensureUnit"
        configToml=${withApps.activationPackage}/home-files/.config/appherder/config.toml
        grep -q '^\[sources\.example\]' "$configToml"
        grep -q '^\[env\.example\]' "$configToml"
        grep -q '^\[env\.env_only\]' "$configToml"
        grep -q 'type = "json"' "$configToml"
        grep -q 'https://example.com/latest.json' "$configToml"

        touch $out
      '';
    };
  };
}

{ pkgs, lib, ... }:

# Nullpunkt Systems Paddle Sandbox License API at https://api-sandbox.nullpunkt.xenoo.dev.
# Cloudflare hostname -> "main" tunnel -> nginx (127.0.0.1:8081) -> 127.0.0.1:8787.
# Static CGO_ENABLED=0 Go binary (SQLite WAL) built on xenoo and deployed to
# /var/lib/np-license-api/bin/np-license-api. Secrets live in /etc/np-license-api/env
# (root:np-license-api 0640, never in the Nix store).
let
  binary = "/var/lib/np-license-api/bin/np-license-api";
  proxy = ''
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto https;
    proxy_set_header X-Forwarded-For $http_cf_connecting_ip;
    proxy_set_header X-Real-IP $http_cf_connecting_ip;
  '';
in
{
  users.groups.np-license-api = { };
  users.users.np-license-api = {
    isSystemUser = true;
    group = "np-license-api";
    home = "/var/lib/np-license-api";
  };

  systemd.tmpfiles.rules = [
    "d /var/lib/np-license-api 0750 np-license-api np-license-api -"
    "d /var/lib/np-license-api/bin 0755 root np-license-api -"
    "d /var/lib/np-license-api/data 0750 np-license-api np-license-api -"
    "d /etc/np-license-api 0750 root np-license-api -"
  ];

  systemd.services.np-license-api = {
    description = "Nullpunkt Systems Mullvad-Style Offline License API (Paddle Sandbox)";
    wantedBy = [ "multi-user.target" ];
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    unitConfig.ConditionPathExists = binary;
    environment = {
      NP_LICENSE_LISTEN = "127.0.0.1:8787";
      NP_LICENSE_DB = "/var/lib/np-license-api/data/licenses.db";
      NP_ONLINE_KID = "pro-online-2026-v1";
      NP_ONLINE_SIGNING_KEY = "/etc/np-license-api/online-pro.key";
      PADDLE_API_BASE_URL = "https://sandbox-api.paddle.com";
      NP_CORS_ORIGINS = "https://nullpunkt.xenoo.dev";
      NP_ALLOW_LOCALHOST_CORS = "true";
      NP_TRUST_PROXY = "true";
    };
    serviceConfig = {
      ExecStart = binary;
      EnvironmentFile = "-/etc/np-license-api/env";
      User = "np-license-api";
      Group = "np-license-api";
      Restart = "on-failure";
      RestartSec = 2;
      LimitNOFILE = 65536;
      MemoryMax = "256M";
      NoNewPrivileges = true;
      ProtectSystem = "strict";
      ReadWritePaths = [ "/var/lib/np-license-api/data" ];
      ReadOnlyPaths = [ "/etc/np-license-api" "/var/lib/np-license-api/bin" ];
      ProtectHome = true;
      PrivateTmp = true;
      PrivateDevices = true;
      ProtectKernelTunables = true;
      ProtectControlGroups = true;
      RestrictAddressFamilies = [ "AF_INET" "AF_INET6" ];
      MemoryDenyWriteExecute = true;
    };
  };

  services.nginx.virtualHosts."api-sandbox.nullpunkt.xenoo.dev" = {
    serverName = "api-sandbox.nullpunkt.xenoo.dev";
    listen = [ { addr = "127.0.0.1"; port = 8081; } ];
    locations."/" = {
      proxyPass = "http://127.0.0.1:8787";
      extraConfig = proxy + ''
        proxy_set_header Connection "";
        client_max_body_size 2m;
        proxy_read_timeout 30s;
        proxy_send_timeout 30s;
      '';
    };
  };
}

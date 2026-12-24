---
title: Quick start
description: Run the RF4 standalone simulator from the Windows bundle
---

# Quick start

1. Download [RF4 Hub](https://github.com/OpenFisherCommunity/RF4_HUB/releases/latest), extract the desktop ZIP and open RF4Hub.exe.
2. Select the game folder containing rf4_x64.exe (4.0.25034). Let Hub install a matching server or import the original Windows server ZIP.
3. Create an environment and choose Play. Use a player account, separate from the admin account.
4. For LAN play, start a LAN session in a vanilla environment, create player accounts and copy the invitation. Guests select Join a friend and paste the invitation. Only the host starts a server.

## 5. Admin panel

Open `http://127.0.0.1:9500/admin/` from the control center. The Windows bundle uses `admin` / `admin123` as the default administrator. Restart the server after changing the default administrator, player password, or ports.

## Troubleshooting

### The client cannot log in

Run diagnostics from RF4 Hub and check the target address, ports 443 and 9341, and the hosts, certificate, and log state it reports.

### Services do not become ready

Review the control-center logs and the `logs/` directory. Check `/api/status` for the running build and source directory.

### Data breaks after a preview update

Stop all services and restore `data/`, `config.yaml`, and `certs/` from backup. Do not replace an existing save with an empty database.

## Next steps

- [Deployment](./deployment.md)
- [Admin console](../gameplay/admin.md)
- [Full deployment guide](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/deploy.md)

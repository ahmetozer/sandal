# Configuration

Each sub command will be configured by, flags and you can find details under [/commands/*](../commands/index.md) pages.  
Project wide configurations are use environment variables for setting.

## Environment Variables

You can list default, current and defined environement variable configuration with `sandal help` command.

```bash
sandal help
System variable information:
  Variable Name             Set by user                         Used as                             Default
  SANDAL_LIB_DIR            /tmp/sandal/lib                     /tmp/sandal/lib                     /var/lib/sandal
  SANDAL_RUN_DIR            /tmp/sandal/run                     /tmp/sandal/run                     /var/run/sandal
  SANDAL_IMAGE_DIR                                              /tmp/sandal/lib/image               /var/lib/sandal/image
  SANDAL_STATE_DIR                                              /tmp/sandal/lib/state               /var/lib/sandal/state
  SANDAL_CHANGE_DIR                                             /tmp/sandal/lib/changedir           /var/lib/sandal/changedir
  SANDAL_SNAPSHOT_DIR                                           /tmp/sandal/lib/snapshot            /var/lib/sandal/snapshot
  SANDAL_KERNEL_DIR                                             /tmp/sandal/lib/kernel              /var/lib/sandal/kernel
  SANDAL_TEMP_DIR                                               /tmp/sandal/lib/tmp                 /var/lib/sandal/tmp
  SANDAL_ROOTFSDIR                                              /tmp/sandal/run/rootfs              /var/run/sandal/rootfs
  SANDAL_IMMUTABLEIMAGEDIR                                      /tmp/sandal/run/immutable           /var/run/sandal/immutable
  SANDAL_HOST_NET           172.19.0.1/24,fd34:0135:0127::1/64  172.19.0.1/24,fd34:0135:0127::1/64  172.16.0.1/24,fd34:0135:0123:0:%uv4%::1/120,%uv6%:%uv4%::1/64
  SANDAL_SOCKET                                                 /tmp/sandal/run/sandal.sock         /var/run/sandal/sandal.sock
  SANDAL_LOG_LEVEL          debug                               debug                               warn
```

!!! note "macOS Defaults"
    On macOS, the default paths differ from Linux:

    - `SANDAL_LIB_DIR`: `~/.sandal/lib`
    - `SANDAL_RUN_DIR`: `~/.sandal/run`

    All derived paths (IMAGE_DIR, STATE_DIR, etc.) cascade from these base directories.

### SANDAL_LIB_DIR

This variable provides path for working directory for project which keeps the files.

### SANDAL_RUN_DIR

Directory allocation for current runtime such as mountings. After system reboot, those directories can be deleted by your operating system
and sandal will be re-allocate those paths.

### SANDAL_IMAGE_DIR

Default path for images such as SquashFS or Disk images.

### SANDAL_STATE_DIR

Your container execution configurations and states will save under given directory.

### SANDAL_CHANGE_DIR

File and folder changes under container will save under this directory.  
This has no effect unless you have been set -chdir argument while starting up the container.

### SANDAL_SNAPSHOT_DIR

Container snapshots created with `sandal snapshot` are stored under this directory.

### SANDAL_KERNEL_DIR

Cached Linux kernels and initramfs images used for VM execution are stored under this directory.

### SANDAL_TEMP_DIR

Temporary files created during image pulls and other operations are stored under this directory.

### SANDAL_ROOTFSDIR

Root file system which is seen by container environment. It is combunation if lowerlayers, mounted valumes and changes which is made in container.

### SANDAL_IMMUTABLEIMAGEDIR

Immutable images are require to be mounted to operating system for using at containers.

### SANDAL_HOST_NET

Default host network configuration. Comma-separated list of CIDRs for the `sandal0` bridge — typically one IPv4 entry, one ULA IPv6 entry, and one public-prefix template.

Two template placeholders are supported, both prefixed `u` for "upstream-derived":

- **`%uv4%`** — upstream interface's IPv4 written as two zero-suppressed hex hextets (e.g. `192.168.1.15` → `c0a8:10f`). Resolved **once at startup** from the first global IPv4 on `SANDAL_UPSTREAM_IF`, falling back to the default-route interface. Substitutes `0:0` + warning when no IPv4 is available.
- **`%uv6%`** — upstream IPv6 prefix's first four hextets, no trailing colon (e.g. `2001:db8:aaaa:1::/64` → `2001:db8:aaaa:1`). **Re-resolved on every upstream prefix event** by the renumber service. Entries containing `%uv6%` are "dynamic" — they are not applied at bridge create but are reconciled by the renumber service against the live prefix.

Default: `172.16.0.1/24,fd34:0135:0123:0:%uv4%::1/120,%uv6%:%uv4%::1/64`

With host IPv4 `192.168.1.15` and ISP prefix `2001:db8:aaaa:1::/64` this resolves to:

```
172.16.0.1/24                              (static IPv4)
fd34:0135:0123:0:c0a8:10f::1/120           (static ULA, IPv4 in IID)
2001:db8:aaaa:1:c0a8:10f::1/64             (dynamic — public, IPv4 in IID)
```

The dynamic entry is **owned by the template**: the renumber service applies it verbatim. If you write your own SANDAL_HOST_NET without `%uv6%`, sandal0's public address uses a stable interface ID derived from a hash of the uplink's MAC address (falling back to the uplink IPv4 as `%uv4%::1`), so it never takes the router's typical `<prefix>::1`.

To disable both embeddings, write a value with no tokens: `SANDAL_HOST_NET="172.16.0.1/24,fd34:0135:0123::1/120"`.

### SANDAL_UPSTREAM_IF

Interface name (e.g. `eth0`, `enp1s0`) that the daemon watches for upstream IPv6 prefix changes.  
**Empty (default): auto-detect from the host's default route, retried every 5 s until one exists.** Set explicitly to override.  
See [Dynamic IPv6](dynamic-ipv6.md).

### SANDAL_IPV6_MODE

Selects how the upstream prefix is learned. One of:

- *empty (default)* — auto-detect from the upstream interface state. Picks `pd` if a routed delegation is visible (a non-`/64` IPv6 route via the upstream installed by something other than the kernel/RA), otherwise picks `ndp-proxy`.
- `ndp-proxy` — same `/64` on upstream and `sandal0`, with kernel NDP proxy entries on the upstream for each container IP. Use this if your upstream router announces an on-link `/64` via RA.
- `pd` — sandal runs a DHCPv6-PD client on the upstream interface and sub-allocates a `/64` for `sandal0`. Use this if your upstream supports DHCPv6 Prefix Delegation.
- `off` — feature disabled even when `SANDAL_UPSTREAM_IF` is set; `sandal0` keeps `SANDAL_HOST_NET`'s static IPv6.

See [Dynamic IPv6](dynamic-ipv6.md).

### SANDAL_IPV6_PD_HINT

Optional prefix length hint sent in DHCPv6-PD requests (e.g. `60` to ask the server for a `/60`). Only meaningful when `SANDAL_IPV6_MODE=pd`. Empty (the default) sends no hint.

### LOOP_DEVICE_PREFIX

Path prefix of loop device nodes; the loop number is appended. Default `/dev/loop`. On Android set it to `/dev/block/loop`.

When a node is missing, sandal creates it with the device number read from `/sys/block/loopN/dev`, so it is correct even when the minor is not `N` (kernels with `loop.max_part` set).

### LOOP_CONTROL_PATH

Path of the loop control device. Default `/dev/loop-control`, which is also where Android keeps it, so it does not follow `LOOP_DEVICE_PREFIX`.

### SANDAL_SOCKET

Socket location of the sandal state service.

### SANDAL_LOG_LEVEL

Sandal software supports leveled logging and by default runs as `warn` mode.  
Supported levels are:

- debug
- info
- warn
- error

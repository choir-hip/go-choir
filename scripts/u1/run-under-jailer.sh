#!/usr/bin/env bash
# U1F: does a plain NixOS guest boot under the real Firecracker jailer?
# Station U1F of the service VM build plan. Developer-side; nothing here is
# deployed. Run by the lead, as root, on a SITE host (Node A), never on home.
#
#   run-under-jailer.sh --build-only [--image-out-link]       build, print paths and sizes
#   run-under-jailer.sh [--image DIR] --confirm-site <scratch> boot, check, clean
#   run-under-jailer.sh --print-plan [fake path flags] [<scratch>]   print every command
#
# What it touches: only <scratch> (under /tmp or /var/tmp, must be empty), one
# throwaway cgroup directory it creates and removes, and the one process
# tree it starts. It writes no vmctl state, no tap, no iptables/nftables
# rule, no cgroup of a computer, no file under the vm-state directory. See
# the "Harmless by construction" block of the plan in the lead's report; the
# same facts are repeated beside each step below.
#
# Exit status: 0 PASS, 1 FAIL (the guest or the jail did not do it), 2 refused
# (a precondition did not hold, nothing was started).
#
# Never run with `set -x`: the unit's environment holds secrets and this
# script reads exactly four keys from it.

set -u
set -o pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

# ---- constants (each one cites the launch code it mirrors) -------------------
# The VMM uid. vmctl's VMM range is 900000..904095 (internal/vmmanager/
# confinement.go:36-37); systemd's container range is 524288..1879048191, its
# foreign range starts at 2147352576 and the dynamic-user range is
# 61184..65519. 2000000000 is in none of them, fits in 31 bits, and is far
# above every uid a person, a service or vmctl can hold. gid = uid, as
# jailerArgs does (confinement.go:391-392).
PROBE_UID=2000000000
UNIT=go-choir-vmctl.service            # nix/choir-site.nix:317 (systemd.services.go-choir-vmctl)
MIN_FREE_MEM_KIB=$((8 * 1024 * 1024))  # refuse under 8 GiB MemAvailable
GUEST_VCPU=1
GUEST_MEM_MIB=256
DATA_MIB=64
GUEST_PORT=8085                        # site_mode.go passes 8085 (plan C12); the guest ignores it here
WAIT_SECS=120                          # wait for U1-OK
JAILER_EXIT_SECS=30                    # jailerExitTimeout, confinement.go:61
GUEST_EXIT_SECS=20                     # after U1-OK, how long the guest has to reboot itself away
WATCHDOG_SECS=300                      # hard ceiling on the whole run
# jailerArgs values for the default JailerConfig (confinement.go:36-50),
# with the guest's shape: memory.high = (mem + 1024 MiB) << 20, cpu.max =
# (vcpus + 1) * 100000 / 100000.
PIDS_MAX=128 CPU_WEIGHT=100 IO_WEIGHT=100 NOFILE=2048
MEM_HIGH=$(( (GUEST_MEM_MIB + 1024) << 20 ))
CPU_MAX="$(( (GUEST_VCPU + 1) * 100000 )) 100000"
# jailerKeepCaps, confinement.go:110: what the launch thread leaves the jailer.
KEEP_CAPS=+sys_admin,+mknod,+chown,+setuid,+setgid,+dac_override
PROBE_OOM_SCORE_ADJ=900                # real launch: 500 (process_control.go:22); 900 is more killable

# ---- arguments ---------------------------------------------------------------
PLAN=0 BUILD_ONLY=0 CONFIRM_SITE=0 API_SOCK=0 BALLOON=0 DISCARD=0
IMAGE="" SCRATCH="" F_JAILER="" F_FC="" F_MKFS=""
usage() { sed -n '2,22p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 2; }
while [ $# -gt 0 ]; do
	case "$1" in
	--print-plan) PLAN=1 ;;
	--build-only) BUILD_ONLY=1 ;;
	--confirm-site) CONFIRM_SITE=1 ;;
	--image) shift; IMAGE=${1:-} ;;
	--home-shape) API_SOCK=1 BALLOON=1 DISCARD=1 ;;
	--api-sock) API_SOCK=1 ;;
	--balloon) BALLOON=1 ;;
	--discard) DISCARD=1 ;;
	--jailer-bin) shift; F_JAILER=${1:-} ;;
	--firecracker-bin) shift; F_FC=${1:-} ;;
	--mkfs-bin) shift; F_MKFS=${1:-} ;;
	-h|--help) usage ;;
	-*) echo "unknown flag $1" >&2; exit 2 ;;
	*) if [ -z "$SCRATCH" ]; then SCRATCH=$1; else echo "one scratch directory only" >&2; exit 2; fi ;;
	esac
	shift
done
if [ "$PLAN" = 0 ] && { [ -n "$F_JAILER" ] || [ -n "$F_FC" ] || [ -n "$F_MKFS" ]; }; then
	echo "refused: --jailer-bin, --firecracker-bin and --mkfs-bin are for --print-plan only; a real run takes the binaries the running vmctl unit names" >&2
	exit 2
fi

NIX=(nix --extra-experimental-features 'nix-command flakes')
BUILD_CMD=("${NIX[@]}" build --no-link --print-out-paths ${U1_NIX_BUILD_ARGS:-} -f "$HERE/probe.nix" image)

refuse() { echo "refused: $*" >&2; exit 2; }
note() { printf '%s\n' "$*"; }
# q prints a command line with shell quoting; X runs it (or, in plan mode,
# only prints it).
q() { printf '%q ' "$@"; printf '\n'; }
X() { if [ "$PLAN" = 1 ]; then printf '  + '; q "$@"; return 0; fi; "$@"; }

# ---- --build-only ------------------------------------------------------------
if [ "$BUILD_ONLY" = 1 ]; then
	[ -f "$HERE/probe.nix" ] || refuse "probe.nix is not beside this script; --build-only needs the repository checkout"
	note "build: ${BUILD_CMD[*]}"
	if [ "$PLAN" = 1 ]; then exit 0; fi
	out=$("${BUILD_CMD[@]}") || { echo "build failed" >&2; exit 1; }
	out=$(printf '%s\n' "$out" | tail -n 1)
	note "image: $out"
	ls -l "$out" | sed 's/^/  /'
	note "closure (nix path-info -Sh): $("${NIX[@]}" path-info -Sh "$out" 2>/dev/null | awk '{print $2, $3}')"
	note "kernel: $(cat "$out/kernel-version")"
	note "kernel-params: $(cat "$out/kernel-params")"
	note "next: nix copy --to ssh://<node-a> $out    then, on node A as root:"
	note "  $0 --image $out --confirm-site <scratch-dir>"
	exit 0
fi

# ---- preconditions (a real run refuses; --print-plan only reports) ------------
if [ -z "$SCRATCH" ] && [ "$PLAN" = 1 ]; then SCRATCH=/var/tmp/u1f-example; fi
[ -n "$SCRATCH" ] || usage
RAND=$(od -An -N4 -tx1 /dev/urandom 2>/dev/null | tr -d ' \n')
[ -n "$RAND" ] || RAND=$(printf '%08x' $$)
# A jailer id (jailerIDPattern, confinement.go:~261: ^[A-Za-z0-9-]{1,64}$) that
# cannot be a vm-* or service-* id.
ID="u1f-probe-$RAND"
CG_PARENT="u1f-probe-$RAND"            # a throwaway parent directly under the cgroup root
CG_ROOT=/sys/fs/cgroup

precheck() { # name test-command-string message
	if [ "$PLAN" = 1 ]; then note "  CHECK $1 (refuses with: $3)"; return 0; fi
	if ! eval "$2"; then refuse "$3"; fi
}

if [ "$PLAN" = 0 ]; then
	[ "$CONFIRM_SITE" = 1 ] || refuse "pass --confirm-site: a home host's reconciler reaps a Firecracker no ownership names (internal/vmctl/host_capacity.go:163-170); this must run on a site (Node A while it is a site)"
fi
precheck root '[ "$(id -u)" = 0 ]' "must run as root"
precheck kvm '[ -c /dev/kvm ] && [ -w /dev/kvm ]' "/dev/kvm is missing or not writable"
precheck mem '[ "$(awk "/^MemAvailable:/{print \$2}" /proc/meminfo)" -ge '"$MIN_FREE_MEM_KIB"' ]' "MemAvailable is under 8 GiB: the probe never runs where it could pressure a computer"
SC_REAL=$SCRATCH
if [ "$PLAN" = 0 ]; then
	[ -d "$SCRATCH" ] || refuse "scratch directory $SCRATCH does not exist"
	SC_REAL=$(cd "$SCRATCH" && pwd -P) || refuse "scratch directory unreadable"
fi
case "$SC_REAL" in
/tmp/?*|/var/tmp/?*) ;;
*) [ "$PLAN" = 1 ] && note "  (plan) scratch $SC_REAL is outside /tmp and /var/tmp: a real run refuses" || refuse "scratch directory must be under /tmp or /var/tmp (got $SC_REAL)" ;;
esac
precheck empty '[ -z "$(ls -A "$SC_REAL")" ]' "scratch directory $SC_REAL is not empty"
precheck uid-no-process '! awk '"'"'/^Uid:/ && ($2=='"$PROBE_UID"' || $3=='"$PROBE_UID"' || $4=='"$PROBE_UID"' || $5=='"$PROBE_UID"') {f=1} END{exit !f}'"'"' /proc/[0-9]*/status 2>/dev/null' "a process already runs as uid $PROBE_UID"
precheck uid-no-user '! getent passwd '"$PROBE_UID"' >/dev/null' "uid $PROBE_UID has a passwd entry"
precheck cgroup2 '[ "$(stat -f -c %T '"$CG_ROOT"')" = cgroup2fs ]' "$CG_ROOT is not a cgroup v2 mount"
precheck cgroup-controllers '(for c in cpu io memory pids; do grep -qw "$c" '"$CG_ROOT"'/cgroup.subtree_control || exit 1; done)' "the cgroup root does not already enable cpu io memory pids: the jailer would write the root's subtree_control, which this probe never does"
precheck cgroup-free '[ ! -e '"$CG_ROOT/$CG_PARENT"' ]' "cgroup $CG_PARENT already exists"
precheck no-id-process '! cat /proc/[0-9]*/cmdline 2>/dev/null | tr "\0" " " | grep -q -- "--id '"$ID"'"' "a process with --id $ID exists"

for t in setpriv unshare timeout cp stat awk sed grep tr od truncate readlink systemctl; do
	command -v "$t" >/dev/null 2>&1 || [ "$PLAN" = 1 ] || refuse "required tool $t not found in PATH"
done
abs() { command -v "$1" 2>/dev/null || printf '%s' "$1"; }
SETPRIV=$(abs setpriv) UNSHARE=$(abs unshare) CP=$(abs cp)

# ---- the binaries the running system uses -------------------------------------
# nix/choir-site.nix:484-494 puts VM_JAILER_BIN (the glibc jailer),
# VM_JAILER_FIRECRACKER_BIN (the static --exec-file), VM_FIRECRACKER_BIN (the
# direct build) and VM_MKFS_EXT4_BIN into the vmctl unit's Environment. We read
# exactly those keys from the running vmctl process's environment and nothing
# else is read or printed.
unit_env() { # key
	local pid
	pid=$(systemctl show -p MainPID --value "$UNIT" 2>/dev/null)
	[ -n "$pid" ] && [ "$pid" -gt 0 ] 2>/dev/null || return 1
	tr '\0' '\n' <"/proc/$pid/environ" 2>/dev/null | sed -n "s/^$1=//p" | head -n 1
}
if [ "$PLAN" = 1 ]; then
	JAILER=${F_JAILER:-/nix/store/FAKE-firecracker/bin/jailer}
	FC_JAILED=${F_FC:-/nix/store/FAKE-firecracker-static/bin/firecracker}
	FC_DIRECT=${F_FC:-/nix/store/FAKE-firecracker/bin/firecracker}
	MKFS=${F_MKFS:-/nix/store/FAKE-e2fsprogs/bin/mkfs.ext4}
	note "binaries (plan: from flags or placeholders; a real run reads VM_JAILER_BIN, VM_JAILER_FIRECRACKER_BIN, VM_FIRECRACKER_BIN, VM_MKFS_EXT4_BIN from the running $UNIT process)"
else
	JAILER=$(unit_env VM_JAILER_BIN) || true
	FC_JAILED=$(unit_env VM_JAILER_FIRECRACKER_BIN) || true
	FC_DIRECT=$(unit_env VM_FIRECRACKER_BIN) || true
	MKFS=$(unit_env VM_MKFS_EXT4_BIN) || true
	for v in JAILER FC_JAILED FC_DIRECT MKFS; do
		eval "p=\${$v}"
		[ -n "$p" ] || refuse "the running $UNIT does not name $v (is vmctl running on this host?)"
		[ -x "$p" ] || refuse "$v=$p is not executable"
		case "$(readlink -f "$p")" in /nix/store/*) ;; *) refuse "$v=$p does not resolve into /nix/store" ;; esac
	done
	# jailedExecError (confinement.go:~1115): the jailed exec file must report the direct build's version.
	fcv_d=$(env -i "$FC_DIRECT" --version 2>/dev/null | head -n 1)
	fcv_j=$(env -i "$FC_JAILED" --version 2>/dev/null | head -n 1)
	[ -n "$fcv_d" ] && [ "$fcv_d" = "$fcv_j" ] || refuse "jailed firecracker version ($fcv_j) differs from the direct build ($fcv_d)"
	note "firecracker: $fcv_j"
fi
note "jailer:    $JAILER"
note "exec file: $FC_JAILED"
note "mkfs.ext4: $MKFS"

# ---- the image ---------------------------------------------------------------
if [ -z "$IMAGE" ]; then
	if [ "$PLAN" = 1 ]; then IMAGE=/nix/store/FAKE-u1f-probe-image
	else
		[ -f "$HERE/probe.nix" ] || refuse "no --image given and probe.nix is not beside this script"
		note "building the image: ${BUILD_CMD[*]}"
		IMAGE=$("${BUILD_CMD[@]}" | tail -n 1) || { echo "build failed" >&2; exit 1; }
	fi
fi
if [ "$PLAN" = 0 ]; then
	for f in vmlinux initrd storedisk.erofs kernel-params kernel-version; do
		[ -f "$IMAGE/$f" ] || refuse "image $IMAGE lacks $f"
	done
	IMG_BYTES=$(( $(stat -c %s "$IMAGE/storedisk.erofs") + $(stat -c %s "$IMAGE/vmlinux") + $(stat -c %s "$IMAGE/initrd") ))
	AVAIL_KIB=$(df -Pk "$SC_REAL" | awk 'NR==2{print $4}')
	[ "$AVAIL_KIB" -ge $(( IMG_BYTES / 1024 + DATA_MIB * 1024 + 131072 )) ] || refuse "scratch filesystem has too little free space for the image and the data disk"
	KVER=$(cat "$IMAGE/kernel-version")
	KPARAMS=$(tr -s ' \n' ' ' <"$IMAGE/kernel-params" | sed 's/ *$//')
else
	KVER=6.18.57 KPARAMS="8250.nr_uarts=1 root=fstab loglevel=4 lsm=landlock,yama,bpf init=<toplevel>/init regInfo=<closure-info>/registration"
fi

# ---- layout ------------------------------------------------------------------
# internal/vmmanager/confinement.go: jailChrootBase/jailDir/jailRoot (:~296-320):
# <base>/<exec file name>/<id>/root. The base here is inside the scratch
# directory, never <state>/.jail.
EXEC_NAME=$(basename "$(readlink -f "$FC_JAILED" 2>/dev/null || echo "$FC_JAILED")")
BASE=$SC_REAL/jail
JDIR=$BASE/$EXEC_NAME/$ID
JROOT=$JDIR/root
CONSOLE=$SC_REAL/console.log
JERR=$SC_REAL/jailer.err
DATA=$SC_REAL/data.img
PIDFILE=$JROOT/$EXEC_NAME.pid          # confinement.go:~1180 (jailRoot/<execName>.pid)

# The boot arguments. Real: microvm kernel params, then console=ttyS0,115200
# reboot=k panic=1 i8042.* guest_port= persistent= vm_id= epoch= <choir.*_url>
# ip= (manager.go:2132-2190). This probe passes the first nine groups
# and omits the choir.* URLs and ip= (no tap, no host services).
BOOT_ARGS="$KPARAMS console=ttyS0,115200 reboot=k panic=1 i8042.noaux i8042.nomux i8042.nopnp i8042.dumbkbd guest_port=$GUEST_PORT persistent=/mnt/persistent vm_id=$ID epoch=1"

# The Firecracker config after rewriteFirecrackerConfigForJail
# (confinement.go:443-492): jail-relative paths, drives named <drive_id>.img.
# Drive order and flags are buildFirecrackerConfig's (manager.go:2076-2105):
# store (read-only, not root), data (read-write, not root); no rootfs drive
# when a store disk is present; no credential drive. No network-interfaces.
build_config() {
	local data_extra="" balloon=""
	[ "$DISCARD" = 1 ] && data_extra=',"io_engine":"Sync","discard":true'
	[ "$BALLOON" = 1 ] && balloon=',"balloon":{"amount_mib":0,"deflate_on_oom":true,"stats_polling_interval_s":5,"free_page_reporting":true}'
	printf '{"boot-source":{"kernel_image_path":"/vmlinux","boot_args":"%s","initrd_path":"/initrd"},"drives":[{"drive_id":"store","path_on_host":"/store.img","is_root_device":false,"is_read_only":true},{"drive_id":"data","path_on_host":"/data.img","is_root_device":false,"is_read_only":false%s}],"machine-config":{"vcpu_count":%d,"mem_size_mib":%d}%s}\n' \
		"$BOOT_ARGS" "$data_extra" "$GUEST_VCPU" "$GUEST_MEM_MIB" "$balloon"
}

if [ "$API_SOCK" = 1 ]; then FC_ARGS=(--api-sock /run/fc.sock --enable-pci --config-file /fc-config.json)  # jailFirecrackerLaunchArgs(true), :~345
else FC_ARGS=(--no-api --enable-pci --config-file /fc-config.json); fi                                       # jailFirecrackerLaunchArgs(false)

# jailerArgs (confinement.go:384-432), with two deliberate differences: the
# parent cgroup is a throwaway directory of ours, and no --netns is given
# (the real launch gives none either: it attaches the VMM to a tap on the
# host network namespace; this probe has no tap and so runs the whole jailer
# in an empty network namespace through `unshare --net`, stricter than real).
JAILER_ARGS=(
	--id "$ID"
	--exec-file "$FC_JAILED"
	--uid "$PROBE_UID" --gid "$PROBE_UID"
	--chroot-base-dir "$BASE"
	--new-pid-ns
	--cgroup-version 2
	--parent-cgroup "$CG_PARENT"
	--cgroup "pids.max=$PIDS_MAX"
	--cgroup "cpu.weight=$CPU_WEIGHT"
	--cgroup "io.weight=$IO_WEIGHT"
	--cgroup "memory.high=$MEM_HIGH" --cgroup "memory.swap.max=0"
	--cgroup "cpu.max=$CPU_MAX"
	--resource-limit "no-file=$NOFILE"
	--
	"${FC_ARGS[@]}"
)
# startWithThreadPolicy (launch_linux.go:22-60) on the jailer: empty
# environment (confinement.go:1156), no_new_privs, bounding set cut to
# jailerKeepCaps. Speculation barriers (PR_SET_SPECULATION_CTRL) have no
# command-line tool and are omitted.
LAUNCH=(env -i "$SETPRIV" --no-new-privs "--bounding-set=-all,$KEEP_CAPS" "$UNSHARE" --net -- "$JAILER" "${JAILER_ARGS[@]}")

if [ "$PLAN" = 1 ]; then
	note ""
	note "PLAN (nothing is executed). id=$ID uid=gid=$PROBE_UID scratch=$SC_REAL"
	note "1. checks listed above (a real run refuses on the first that fails)"
	note "2. layout, all under the scratch directory:"
	X mkdir -m 0700 "$BASE" "$BASE/$EXEC_NAME" "$JDIR" "$JROOT"
	X "$CP" --reflink=auto "$IMAGE/vmlinux" "$JROOT/vmlinux"
	X "$CP" --reflink=auto "$IMAGE/initrd" "$JROOT/initrd"
	X "$CP" --reflink=auto "$IMAGE/storedisk.erofs" "$JROOT/store.img"
	X chmod 0444 "$JROOT/vmlinux" "$JROOT/initrd" "$JROOT/store.img"
	X truncate -s "${DATA_MIB}M" "$DATA"
	X "$MKFS" -F -L go-choir-data "$DATA"
	X ln "$DATA" "$JROOT/data.img"
	X chown "$PROBE_UID:$PROBE_UID" "$JROOT/data.img"
	X chmod 0600 "$JROOT/data.img"
	note "   fc-config.json (0444) = $(build_config)"
	note "3. cgroup parent (removed on exit): mkdir $CG_ROOT/$CG_PARENT"
	note "4. start (stdout = console file, stderr = jailer.err, env empty), background:"
	printf '  + '; q "${LAUNCH[@]}"
	note "5. wait up to ${JAILER_EXIT_SECS}s for the jailer parent to exit 0, read $PIDFILE"
	note "6. confinement check on that pid: Uid/Gid = $PROBE_UID, CapEff 0, NoNewPrivs 1, Seccomp 2, /proc/<pid>/root is the jail root inode (not /), mnt/pid/net namespaces differ from pid 1's, every fd >= 3 is inside the jail or anonymous, cgroup is $CG_PARENT/$ID"
	note "7. echo $PROBE_OOM_SCORE_ADJ > /proc/<pid>/oom_score_adj"
	note "8. wait up to ${WAIT_SECS}s for 'U1-OK' in $CONSOLE; then up to ${GUEST_EXIT_SECS}s for the guest to reboot Firecracker away"
	note "9. cleanup (also on any exit/signal; ${WATCHDOG_SECS}s watchdog): kill only the jailer pid and the pid from $PIDFILE after checking their cmdline carries '--id $ID'; rmdir $CG_ROOT/$CG_PARENT/$ID and $CG_ROOT/$CG_PARENT; rm -rf --one-file-system $BASE $DATA"
	note "10. print PASS/FAIL with the last 40 console lines; the console log and jailer.err stay in the scratch directory"
	exit 0
fi

# ---- cleanup (any exit) -------------------------------------------------------
JPID="" FPID="" CG_MADE=0 STARTED=0 WD=""
ours() { # pid: is it a process we started (cmdline carries our id)?
	[ -r "/proc/$1/cmdline" ] && tr '\0' ' ' <"/proc/$1/cmdline" | grep -q -- "--id $ID"
}
stop_pid() {
	local p=$1 i
	[ -n "$p" ] && ours "$p" || return 0
	kill -TERM "$p" 2>/dev/null
	for i in 1 2 3 4 5 6 7 8 9 10; do kill -0 "$p" 2>/dev/null || return 0; sleep 0.5; done
	ours "$p" && kill -KILL "$p" 2>/dev/null
	return 0
}
cleanup() {
	local rc=$? i
	trap '' EXIT INT TERM HUP
	[ -n "$WD" ] && kill "$WD" 2>/dev/null
	stop_pid "$FPID"
	stop_pid "$JPID"
	if [ "$CG_MADE" = 1 ]; then
		for i in 1 2 3 4 5 6 7 8 9 10; do
			rmdir "$CG_ROOT/$CG_PARENT/$ID" 2>/dev/null
			rmdir "$CG_ROOT/$CG_PARENT" 2>/dev/null && break
			[ -d "$CG_ROOT/$CG_PARENT" ] || break
			sleep 0.5
		done
		[ -d "$CG_ROOT/$CG_PARENT" ] && echo "warning: cgroup $CG_ROOT/$CG_PARENT still exists (processes left in it?)" >&2
	fi
	case "$SC_REAL" in
	/tmp/?*|/var/tmp/?*)
		[ "$STARTED" = 1 ] && rm -rf --one-file-system -- "$BASE" "$DATA" ;;
	esac
	exit "$rc"
}
trap cleanup EXIT
trap 'echo "interrupted" >&2; exit 1' INT TERM HUP
( sleep "$WATCHDOG_SECS"; echo "watchdog: ${WATCHDOG_SECS}s elapsed" >&2; kill -TERM $$ ) &
WD=$!

# ---- lay out the jail like prepareJail (confinement.go:~620-690) ---------------
STARTED=1
IFACES_BEFORE=$(ls /sys/class/net | tr '\n' ' ')
mkdir -m 0700 "$BASE" "$BASE/$EXEC_NAME" "$JDIR" "$JROOT" || { echo "FAIL: cannot create jail directories" >&2; exit 1; }
chown 0:0 "$BASE" "$BASE/$EXEC_NAME" "$JDIR" "$JROOT"
place() { # read-only artifact: reflink if the filesystem allows, else copy (placeReadOnlyCopy)
	if "$CP" --reflink=always "$1" "$2" 2>/dev/null; then echo reflink; else "$CP" "$1" "$2" && echo copy; fi
}
M1=$(place "$IMAGE/vmlinux" "$JROOT/vmlinux") && M2=$(place "$IMAGE/initrd" "$JROOT/initrd") && M3=$(place "$IMAGE/storedisk.erofs" "$JROOT/store.img") || { echo "FAIL: cannot place image files" >&2; exit 1; }
chmod 0444 "$JROOT/vmlinux" "$JROOT/initrd" "$JROOT/store.img"
note "placed: vmlinux=$M1 initrd=$M2 store.img=$M3 (scratch fs: $(stat -f -c %T "$SC_REAL"))"
# data.img: a sparse ext4 (createDataImage, manager.go:~3497-3510: truncate,
# mkfs.ext4 -F -L go-choir-data), hard-linked into the jail, owned by the VMM
# uid, 0600 (prepareJail's Writable branch).
truncate -s "${DATA_MIB}M" "$DATA" && "$MKFS" -F -q -L go-choir-data "$DATA" >/dev/null 2>"$SC_REAL/mkfs.err" || { echo "FAIL: mkfs.ext4 of the data image" >&2; exit 1; }
ln "$DATA" "$JROOT/data.img" && chown "$PROBE_UID:$PROBE_UID" "$JROOT/data.img" && chmod 0600 "$JROOT/data.img" || { echo "FAIL: cannot link the data image into the jail" >&2; exit 1; }
build_config >"$JROOT/fc-config.json"; chmod 0444 "$JROOT/fc-config.json"

# ---- start -------------------------------------------------------------------
mkdir -m 0755 "$CG_ROOT/$CG_PARENT" || { echo "FAIL: cannot create cgroup $CG_PARENT" >&2; exit 1; }
CG_MADE=1
: >"$CONSOLE"; chmod 0600 "$CONSOLE"
"${LAUNCH[@]}" >>"$CONSOLE" 2>"$JERR" &
JPID=$!
FAILMSG=""
fail() { FAILMSG=$1; }
for ((i = 0; i < JAILER_EXIT_SECS * 2; i++)); do kill -0 "$JPID" 2>/dev/null || break; sleep 0.5; done
if kill -0 "$JPID" 2>/dev/null; then fail "jailer parent did not exit within ${JAILER_EXIT_SECS}s"
else
	wait "$JPID"; jrc=$?
	JPID=""
	[ "$jrc" = 0 ] || fail "jailer exited $jrc: $(tail -n 5 "$JERR" | tr '\n' ' ')"
fi
if [ -z "$FAILMSG" ]; then
	for ((i = 0; i < 20; i++)); do [ -s "$PIDFILE" ] && break; sleep 0.25; done
	FPID=$(tr -dc '0-9' <"$PIDFILE" 2>/dev/null)
	if [ -z "$FPID" ] || ! ours "$FPID"; then fail "no Firecracker pid for $ID in $PIDFILE"; FPID=""; fi
fi

# ---- confinement check, while it runs -----------------------------------------
CONF=()
check() { # name ok detail
	if [ "$2" = 1 ]; then CONF+=("ok   $1: $3"); else CONF+=("BAD  $1: $3"); CONF_BAD=1; fi
}
CONF_BAD=0
if [ -n "$FPID" ]; then
	echo "$PROBE_OOM_SCORE_ADJ" >"/proc/$FPID/oom_score_adj" 2>/dev/null
	st=/proc/$FPID/status
	uids=$(awk '/^Uid:/{print $2,$3,$4,$5}' "$st"); gids=$(awk '/^Gid:/{print $2,$3,$4,$5}' "$st")
	check uid "$([ "$uids" = "$PROBE_UID $PROBE_UID $PROBE_UID $PROBE_UID" ] && echo 1 || echo 0)" "Uid: $uids"
	check gid "$([ "$gids" = "$PROBE_UID $PROBE_UID $PROBE_UID $PROBE_UID" ] && echo 1 || echo 0)" "Gid: $gids"
	capeff=$(awk '/^CapEff:/{print $2}' "$st"); check cap_eff_zero "$([ "$((16#$capeff))" = 0 ] && echo 1 || echo 0)" "CapEff $capeff"
	nnp=$(awk '/^NoNewPrivs:/{print $2}' "$st"); check no_new_privs "$([ "$nnp" = 1 ] && echo 1 || echo 0)" "NoNewPrivs $nnp"
	sec=$(awk '/^Seccomp:/{print $2}' "$st"); check seccomp "$([ "$sec" = 2 ] && echo 1 || echo 0)" "Seccomp $sec (threads: $(for t in /proc/$FPID/task/*; do awk '/^Seccomp:/{print $2}' "$t/status"; done | sort -u | tr '\n' ' '))"
	rid=$(stat -L -c %d:%i "/proc/$FPID/root" 2>/dev/null); jid=$(stat -c %d:%i "$JROOT" 2>/dev/null); hid=$(stat -c %d:%i / 2>/dev/null)
	check root_is_jail "$([ -n "$rid" ] && [ "$rid" = "$jid" ] && [ "$rid" != "$hid" ] && echo 1 || echo 0)" "readlink $(readlink "/proc/$FPID/root"), same inode as the jail root: $([ "$rid" = "$jid" ] && echo yes || echo no), same as /: $([ "$rid" = "$hid" ] && echo yes || echo no)"
	for ns in mnt pid net; do
		a=$(readlink "/proc/$FPID/ns/$ns"); b=$(readlink "/proc/1/ns/$ns")
		check "ns_$ns" "$([ -n "$a" ] && [ "$a" != "$b" ] && echo 1 || echo 0)" "$a (pid 1: $b)"
	done
	cg=$(awk -F: '$1=="0"{print $3}' "/proc/$FPID/cgroup")
	check cgroup "$([ "$cg" = "/$CG_PARENT/$ID" ] && echo 1 || echo 0)" "$cg"
	outside=""
	for fd in /proc/$FPID/fd/*; do
		n=${fd##*/}; [ "$n" -ge 3 ] 2>/dev/null || continue
		tgt=$(readlink "$fd" 2>/dev/null)
		case "$tgt" in anon_inode:*|socket:*|pipe:*) continue ;; esac
		a=$(stat -L -c %d:%i "$fd" 2>/dev/null); b=$(stat -c %d:%i "/proc/$FPID/root$tgt" 2>/dev/null)
		[ -n "$a" ] && [ "$a" = "$b" ] || outside="$outside fd$n=$tgt"
	done
	check fds_in_jail "$([ -z "$outside" ] && echo 1 || echo 0)" "${outside:-every fd >= 3 is in the jail or anonymous} (fds 0-2 are the console file and jailer.err by design)"
	[ "$CONF_BAD" = 0 ] || fail "confinement check failed"
fi

# ---- wait for the guest --------------------------------------------------------
GOT=0 GUEST_EXIT="n/a"
if [ -n "$FPID" ]; then
	for ((i = 0; i < WAIT_SECS; i++)); do
		grep -aq 'U1-OK ' "$CONSOLE" 2>/dev/null && { GOT=1; break; }
		grep -aq 'Kernel panic' "$CONSOLE" 2>/dev/null && break
		kill -0 "$FPID" 2>/dev/null || break
		sleep 1
	done
	if [ "$GOT" = 1 ]; then
		for ((i = 0; i < GUEST_EXIT_SECS * 2; i++)); do kill -0 "$FPID" 2>/dev/null || break; sleep 0.5; done
		if kill -0 "$FPID" 2>/dev/null; then GUEST_EXIT="Firecracker still running ${GUEST_EXIT_SECS}s after U1-OK (guest reboot did not end it; stopped by the script)"
		else GUEST_EXIT="Firecracker exited by itself after the guest rebooted"; fi
	fi
fi

# ---- verdict ------------------------------------------------------------------
STAGE=none
c() { grep -aq "$1" "$CONSOLE" 2>/dev/null; }
c 'Linux version' && STAGE="kernel booted"
c 'Run /init as init process\|Freeing initrd memory\|Unpacking initramfs' && STAGE="initrd running"
c 'erofs\|nix-store\|/nix/store' && STAGE="store disk seen"
c 'systemd\[1\]\|Welcome to' && STAGE="systemd running"
c 'Reached target.*Multi-User\|multi-user.target' && STAGE="multi-user reached"
[ "$GOT" = 1 ] && STAGE="U1-OK printed"
IFACES_AFTER=$(ls /sys/class/net | tr '\n' ' ')

echo
echo "---- console (last 40 lines) ----"
tail -n 40 "$CONSOLE" | tr -d '\r' | sed 's/\x1b\[[0-9;]*[A-Za-z]//g'
echo "---- confinement ----"
printf '%s\n' "${CONF[@]:-none (no pid)}"
echo "---- summary ----"
echo "image: $IMAGE   kernel: $KVER   id: $ID   uid: $PROBE_UID"
echo "furthest stage: $STAGE"
echo "guest exit: $GUEST_EXIT"
echo "network interfaces unchanged: $([ "$IFACES_BEFORE" = "$IFACES_AFTER" ] && echo yes || echo "NO: before [$IFACES_BEFORE] after [$IFACES_AFTER]")"
if [ "$GOT" = 1 ] && [ -z "$FAILMSG" ] && ! c 'Kernel panic'; then
	echo "U1F: PASS"
	exit 0
fi
[ -n "$FAILMSG" ] || { c 'Kernel panic' && FAILMSG="kernel panic" || FAILMSG="no U1-OK within ${WAIT_SECS}s or Firecracker exited first"; }
echo "U1F: FAIL ($FAILMSG; furthest stage: $STAGE)"
exit 1

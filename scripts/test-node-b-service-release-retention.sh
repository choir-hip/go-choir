#!/usr/bin/env bash
# Behavioural tests for scripts/node-b-service-release-retention and for the
# service.json step of scripts/node-b-guest-release-materialize (station S4 of
# docs/design/service-vm-build-plan-2026-12-06.md). They drive the real scripts
# against fixture directories: no root, no Nix, no host.
#
#   bash scripts/test-node-b-service-release-retention.sh
#
# Failure list (F12), written before the script:
#   S1  an id the site's own ceiling file names is deleted (however old)
#   S2  an id in a service VM's launch record is deleted
#   S3  the previous ceiling id (the newest other image of the same service)
#       is deleted, or one service's previous is taken for another's
#   S4  an unreferenced old image is NOT deleted (the directory never shrinks)
#   S5  a young image, an image whose service.json cannot be read, a symlink,
#       or an odd name is deleted
#   S6  a missing or invalid ceiling file, a launch record that does not parse,
#       or an image being materialized lets anything be deleted
#   S7  a service directory beside guest-releases changes what the guest
#       release retention prints or deletes
#   S8  the materialize script drops service.json from a service image, or adds
#       one to a computer image
set -u
here="$(cd "$(dirname "$0")" && pwd)"
retention="$here/node-b-service-release-retention"
guest_retention="$here/node-b-guest-release-retention"
materialize="$here/node-b-guest-release-materialize"
fail=0
pass=0
ok() { pass=$((pass + 1)); echo "ok:   $*"; }
bad() { fail=$((fail + 1)); echo "FAIL: $*"; }

root="$(mktemp -d)"
server_pid=""
trap '[ -n "$server_pid" ] && kill "$server_pid" 2>/dev/null; chmod -R u+w "$root" 2>/dev/null; rm -rf "$root"' EXIT

NOW=1800000000
hours() { echo $((NOW - $1 * 3600)); }
iso() { jq -rn --argjson t "$1" '$t | todate'; }

# ids use the nix base32 letters
CURP=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa   # probe: the ceiling's id
PREVP=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb  # probe: previous (newest other)
OLDP=cccccccccccccccccccccccccccccccc   # probe: older still
RECP=dddddddddddddddddddddddddddddddd   # probe: named by a launch record only
CURW=ffffffffffffffffffffffffffffffff   # worker: the ceiling's id
PREVW=gggggggggggggggggggggggggggggggg  # worker: previous
OLDW=hhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhh   # worker: older still
YOUNG=iiiiiiiiiiiiiiiiiiiiiiiiiiiiiiii # a service the ceiling does not name: young, unreferenced
NOSVC=jjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjj # old, no service.json

mkimage() { # RELDIR ID NAME HOURS_AGO  (NAME empty: no service.json)
	local d="$1/$2"
	mkdir -p "$d"
	for f in vmlinux initrd rootfs.ext4 storedisk.erofs kernel-params build.json guest-image-manifest release.json; do echo "$f" >"$d/$f"; done
	[ -n "$3" ] && printf '{"schema":1,"name":"%s"}\n' "$3" >"$d/service.json"
	printf '{"store_path":"/nix/store/%s-choir-service-image-%s","first_current_at":"%s"}\n' "$2" "${3:-x}" "$(iso "$(hours "$4")")" >"$d/installed.json"
}

fixture() { # DIR
	local d="$1"
	rm -rf "$d"
	mkdir -p "$d/rel" "$d/state"
	mkimage "$d/rel" $CURP probe 100
	mkimage "$d/rel" $PREVP probe 200
	mkimage "$d/rel" $OLDP probe 400
	mkimage "$d/rel" $RECP probe 450
	mkimage "$d/rel" $CURW worker 100
	mkimage "$d/rel" $PREVW worker 200
	mkimage "$d/rel" $OLDW worker 300
	mkimage "$d/rel" $YOUNG extra 1
	mkimage "$d/rel" $NOSVC "" 900
	ln -s "$d/rel/$CURP" "$d/rel/kkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkk"
	mkdir -p "$d/rel/not-a-release" "$d/rel/.tmp-leftover"
	touch -t 202001010000 "$d/rel/.tmp-leftover"
	jq -n --arg p "$CURP" --arg w "$CURW" '{schema:1,budget:{mem_mib:4096,disk_gib:64,min_free_disk_gib:20,min_free_mem_mib:4096},
		services:{probe:{image:$p,max_vcpu:1,max_mem_mib:256,max_disk_gib:1},worker:{image:$w,max_vcpu:1,max_mem_mib:256,max_disk_gib:1}}}' >"$d/ceiling.json"
	mkdir -p "$d/state/service-probe" "$d/state/some-computer"
	jq -n --arg r "$RECP" '{release:"",epoch:3,kind:"service",service:{name:"probe",image_id:$r,boot_epoch:3}}' >"$d/state/service-probe/guest-release.json"
	# a computer's record names a computer release, which this script never reads
	echo '{"release":"zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz","epoch":1}' >"$d/state/some-computer/guest-release.json"
}

run_retention() { # DIR [env...]
	local d="$1"
	shift
	env GO_CHOIR_SERVICE_RELEASES_DIR="$d/rel" GO_CHOIR_SERVICE_CEILING="$d/ceiling.json" GO_CHOIR_VM_STATE_DIR="$d/state" GO_CHOIR_NOW_EPOCH=$NOW "$@" bash "$retention" >"$d/out.log" 2>&1
}
exists() { [ -d "$1/rel/$2" ] && [ ! -L "$1/rel/$2" ]; }
expect_kept() { local d="$1" name="$2"; shift 2; for id in "$@"; do exists "$d" "$id" || { bad "$name: $id was deleted"; return; }; done; }
expect_gone() { local d="$1" name="$2"; shift 2; for id in "$@"; do exists "$d" "$id" && { bad "$name: $id was kept"; return; }; done; }
all_ids="$CURP $PREVP $OLDP $RECP $CURW $PREVW $OLDW $YOUNG $NOSVC"
untouched() { [ -L "$1/rel/kkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkk" ] && [ -d "$1/rel/not-a-release" ] && [ -d "$1/rel/.tmp-leftover" ] || bad "$2: a symlink or an odd name was deleted"; }

# S1 to S5
d="$root/t1"; fixture "$d"; run_retention "$d"; rc=$?
[ $rc -eq 0 ] || bad "t1: exit $rc"
expect_kept "$d" "S1 ceiling" $CURP $CURW
expect_kept "$d" "S2 launch record" $RECP
expect_kept "$d" "S3 previous per service" $PREVP $PREVW
expect_gone "$d" "S3 older than previous" $OLDP $OLDW
expect_kept "$d" "S5" $YOUNG $NOSVC
untouched "$d" "S5"
[ $fail -eq 0 ] && ok "the ceiling's ids, the launch record's id, each service's previous, a young image and an unclassifiable image stay; only the older unreferenced images go"

# S4: nothing references them and the directory is not shrunk below what is named
f0=$fail
d="$root/t2"; fixture "$d"
rm -rf "$d/rel/$OLDP" "$d/rel/$OLDW"
run_retention "$d"
expect_kept "$d" "S4" $CURP $PREVP $RECP $CURW $PREVW $YOUNG $NOSVC
[ $fail -eq $f0 ] && ok "with nothing older, nothing goes"

# S3: a previous is the newest OTHER image of the SAME service
f0=$fail
d="$root/t3"; fixture "$d"
jq --arg p "$PREVP" '.services.probe.image = $p' "$d/ceiling.json" >"$d/c2" && mv "$d/c2" "$d/ceiling.json"
run_retention "$d"
# the ceiling now names PREVP (a declaration rolled back): the previous is the newest other probe image, CURP;
# RECP stays for its launch record; OLDP is the newest of nothing and goes
expect_kept "$d" "S3 rolled ceiling" $PREVP $CURP $RECP $CURW $PREVW $YOUNG
expect_gone "$d" "S3 rolled ceiling" $OLDP
[ $fail -eq $f0 ] && ok "a moved ceiling keeps its new id and a previous chosen among the same service's images only"

# S6
# the ceiling and records from the review (S6 b1, b2, nb2): each must stop with a non-zero exit and delete nothing
for case in missing invalid badrecord tmp corruptsvc emptykey emptyrec nonstrrec norec_id symrec badname unreadable unreadsvc recdir recnl ceilnl; do
	f0=$fail
	d="$root/t6$case"; fixture "$d"
	case "$case" in
	missing) rm -f "$d/ceiling.json" ;;
	invalid) echo '{"schema":2,"services":{}}' >"$d/ceiling.json" ;;
	badrecord) echo 'not json' >"$d/state/service-probe/guest-release.json" ;;
	tmp) mkdir -p "$d/rel/.tmp-xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx" ;;
	# b1: a service whose value is not an object, ahead of a valid one (the old script dropped probe's entry and deleted the image the ceiling names)
	corruptsvc) jq --arg p "$CURP" '.services = {bad: 123, probe: {image: $p, max_vcpu: 1, max_mem_mib: 256, max_disk_gib: 1}}' "$d/ceiling.json" >"$d/c2" && mv "$d/c2" "$d/ceiling.json" ;;
	emptykey) jq '.services[""] = {image: "invalid"}' "$d/ceiling.json" >"$d/c2" && mv "$d/c2" "$d/ceiling.json" ;;
	# b2: an empty, non-string or absent image id in a record that exists
	emptyrec) echo '{"kind":"service","service":{"name":"probe","image_id":""}}' >"$d/state/service-probe/guest-release.json" ;;
	nonstrrec) echo '{"kind":"service","service":{"name":"probe","image_id":7}}' >"$d/state/service-probe/guest-release.json" ;;
	norec_id) echo '{"kind":"service","service":{"name":"probe"}}' >"$d/state/service-probe/guest-release.json" ;;
	# nb2: a symlinked service entry, an unreadable state directory; and an image with an odd service name, which is only kept
	symrec) mkdir -p "$d/elsewhere" && mv "$d/state/service-probe" "$d/elsewhere/service-probe" && ln -s "$d/elsewhere/service-probe" "$d/state/service-probe" ;;
	# a name with an embedded newline passes a line-wise match for "probe": it must be unclassified (kept), not taken for probe's
	badname) printf '{"schema":1,"name":"probe\\n"}\n' >"$d/rel/$OLDP/service.json" ;;
	unreadsvc) chmod 000 "$d/state/service-probe" ;;
	recdir) rm -f "$d/state/service-probe/guest-release.json" && mkdir "$d/state/service-probe/guest-release.json" ;;
	# an id followed by a newline is not a release id (a line-wise grep passes it)
	recnl) jq --arg r "$RECP"$'\n' '.service.image_id = $r' "$d/state/service-probe/guest-release.json" >"$d/r2" && mv "$d/r2" "$d/state/service-probe/guest-release.json" ;;
	ceilnl) jq --arg p "$CURP"$'\n' '.services.probe.image = $p' "$d/ceiling.json" >"$d/c2" && mv "$d/c2" "$d/ceiling.json" ;;
	unreadable) chmod 000 "$d/state" ;;
	esac
	run_retention "$d"; rc=$?
	chmod 755 "$d/state" "$d/state/service-probe" 2>/dev/null
	case "$case" in
	tmp) [ $rc -eq 0 ] || bad "S6 $case: exit $rc, a materialize in progress is not a failure" ;;
	badname) [ $rc -eq 0 ] || bad "S6 $case: exit $rc, an image with an odd name must only be kept" ;;
	*) [ $rc -ne 0 ] || bad "S6 $case: exit 0, a failure must exit non-zero" ;;
	esac
	if [ "$case" = badname ]; then
		expect_kept "$d" "S6 $case" $CURP $PREVP $OLDP $RECP $CURW $PREVW $YOUNG $NOSVC
		expect_gone "$d" "S6 $case" $OLDW
	else
		expect_kept "$d" "S6 $case" $all_ids
	fi
	[ $fail -eq $f0 ] && ok "$case: nothing is deleted"
done
f0=$fail
d="$root/t6badid"; fixture "$d"
jq '.services.probe.image = "short"' "$d/ceiling.json" >"$d/c2" && mv "$d/c2" "$d/ceiling.json"
run_retention "$d"; rc=$?
[ $rc -ne 0 ] || bad "S6 badid: exit 0, a failure must exit non-zero"
expect_kept "$d" "S6 badid" $all_ids
[ $fail -eq $f0 ] && ok "a ceiling that names no release id: nothing is deleted"

# S9: the ceiling every site gets before any service is declared. With no images
# nothing happens and the exit is 0; with leftover images of services that are no
# longer declared, each such service keeps its newest image (the previous id per
# service, so a declaration that comes back finds its bytes), older ones go.
empty_ceiling() { echo '{"schema":1,"budget":{"mem_mib":4096,"disk_gib":64,"min_free_disk_gib":20,"min_free_mem_mib":4096},"services":{}}' >"$1/ceiling.json"; }
f0=$fail
d="$root/t9a"; fixture "$d"; empty_ceiling "$d"; rm -rf "$d/rel" "$d/state"; mkdir "$d/rel" "$d/state"
run_retention "$d"; rc=$?
[ $rc -eq 0 ] || bad "S9: an empty services object with no images exited $rc: $(cat "$d/out.log")"
[ $fail -eq $f0 ] && ok "empty services, no images: exit 0, nothing to delete"
f0=$fail
d="$root/t9b"; fixture "$d"; empty_ceiling "$d"; rm -rf "$d/state/service-probe"
run_retention "$d"; rc=$?
[ $rc -eq 0 ] || bad "S9: an empty services object with leftover images exited $rc: $(cat "$d/out.log")"
expect_kept "$d" "S9 empty services" $CURP $CURW $YOUNG $NOSVC
expect_gone "$d" "S9 empty services" $PREVP $OLDP $RECP $PREVW $OLDW
untouched "$d" "S9"
[ $fail -eq $f0 ] && ok "empty services, leftover images: exit 0, each undeclared service keeps its newest image, older ones and nothing else go"

# a release "directory" that is a file is a misconfiguration, not an absence
f0=$fail
d="$root/t8f"; fixture "$d"; rm -rf "$d/rel"; echo x >"$d/rel"
run_retention "$d"; rc=$?
[ $rc -ne 0 ] || bad "S10: a file in place of the directory exited 0"
[ $fail -eq $f0 ] && ok "a non-directory release path fails"

# an absent directory is not an error
f0=$fail
d="$root/t7"; fixture "$d"; rm -rf "$d/rel"
run_retention "$d" || bad "no directory: nonzero exit"
[ $fail -eq $f0 ] && ok "no service releases directory: nothing to do, exit 0"

# S7: the guest release retention is the same with a service directory beside it
cat >"$root/stub.py" <<'PY'
import http.server, sys
body = open(sys.argv[2], "rb").read()
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200); self.send_header("Content-Type", "application/json"); self.end_headers(); self.wfile.write(body)
    def log_message(self, *a): pass
s = http.server.HTTPServer(("127.0.0.1", 0), H)
open(sys.argv[1], "w").write(str(s.server_address[1])); s.serve_forever()
PY
guest_fixture() { # DIR WITH_SERVICES
	local g="$1" with="$2"
	rm -rf "$g"
	mkdir -p "$g/lib/guest-releases" "$g/lib/vm-state"
	for pair in "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa 10" "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb 20" "cccccccccccccccccccccccccccccccc 300" "dddddddddddddddddddddddddddddddd 400"; do
		set -- $pair
		mkimage "$g/lib/guest-releases" "$1" "" "$2"
	done
	ln -s "/nix/store/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-go-choir-guest-image" "$g/lib/guest"
	if [ "$with" = yes ]; then
		mkimage_dir="$g/lib/service-releases"
		mkdir -p "$mkimage_dir"
		mkimage "$mkimage_dir" $CURP probe 1000
		mkimage "$mkimage_dir" $OLDP probe 2000
	fi
}
echo '{"retain":true,"current":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","complete":true,"in_use":[]}' >"$root/answer.json"
rm -f "$root/port"
python3 -I "$root/stub.py" "$root/port" "$root/answer.json" &
server_pid=$!
for _ in $(seq 1 50); do [ -s "$root/port" ] && break; sleep 0.1; done
url="http://127.0.0.1:$(cat "$root/port")"
run_guest() { # DIR
	env GO_CHOIR_GUEST_RELEASES_DIR="$1/lib/guest-releases" GO_CHOIR_GUEST_LINK="$1/lib/guest" GO_CHOIR_VMCTL_URL="$url" GO_CHOIR_VM_STATE_DIR="$1/lib/vm-state" GO_CHOIR_NOW_EPOCH=$NOW bash "$guest_retention" 2>&1 | sed "s|$1|DIR|g"
}
f0=$fail
guest_fixture "$root/g1" no
guest_fixture "$root/g2" yes
out1="$(run_guest "$root/g1")"; out2="$(run_guest "$root/g2")"
ls "$root/g1/lib/guest-releases" >"$root/ls1"; ls "$root/g2/lib/guest-releases" >"$root/ls2"
[ "$out1" = "$out2" ] || bad "S7: the guest retention printed something else with a service directory present"
cmp -s "$root/ls1" "$root/ls2" || bad "S7: the guest releases left differ with a service directory present"
[ -d "$root/g2/lib/service-releases/$CURP" ] && [ -d "$root/g2/lib/service-releases/$OLDP" ] || bad "S7: the guest retention touched the service directory"
[ -n "$out1" ] || bad "S7: the guest retention printed nothing"
grep -q 'deleted release' <<<"$out1" || bad "S7: the fixture deleted nothing, so the comparison proves little"
[ $fail -eq $f0 ] && ok "guest-releases retention prints and deletes the same with a service directory beside it, and never touches it"
kill "$server_pid" 2>/dev/null; wait "$server_pid" 2>/dev/null; server_pid=""

# S8
if cp --reflink=auto /dev/null "$root/.cpprobe" 2>/dev/null; then
	f0=$fail
	src="$root/src"; mkdir -p "$src/storedisk-none"
	svc_src="$root/9qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq-service"; cmp_src="$root/8ppppppppppppppppppppppppppppppp-computer"
	for s in "$svc_src" "$cmp_src"; do
		mkdir -p "$s"
		for f in vmlinux initrd rootfs.ext4 storedisk.erofs kernel-params build.json guest-image-manifest release.json; do echo "$f" >"$s/$f"; done
	done
	printf '{"schema":1,"name":"probe"}\n' >"$svc_src/service.json"
	# store hashes use the nix alphabet: the digits 0-9, no e o u t
	svc_id=$(basename "$svc_src" | cut -c1-32); cmp_id=$(basename "$cmp_src" | cut -c1-32)
	mkdir -p "$root/mrel"
	env GO_CHOIR_RELEASE_REFLINK=auto bash "$materialize" "$svc_src" "$root/mrel" >"$root/mat.log" 2>&1
	env GO_CHOIR_RELEASE_REFLINK=auto bash "$materialize" "$cmp_src" "$root/mrel" >>"$root/mat.log" 2>&1
	[ -f "$root/mrel/$svc_id/service.json" ] && [ "$(jq -r .name "$root/mrel/$svc_id/service.json")" = probe ] || bad "S8: service.json was not materialized ($(cat "$root/mat.log"))"
	[ -f "$root/mrel/$cmp_id/installed.json" ] && [ ! -e "$root/mrel/$cmp_id/service.json" ] || bad "S8: a computer image got a service.json or was not materialized"
	[ -f "$root/mrel/$svc_id/installed.json" ] && [ -f "$root/mrel/$svc_id/storedisk.erofs" ] || bad "S8: the service release lacks its other files"
	[ $fail -eq $f0 ] && ok "materialize copies service.json for a service image and only then"
else
	echo "skip: the materialize case needs GNU coreutils (cp --reflink)"
fi

echo "node-b-service-release-retention tests: $pass passed, $fail failed"
[ "$fail" -eq 0 ]

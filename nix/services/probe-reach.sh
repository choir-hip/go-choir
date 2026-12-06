# The probe service's on-demand reach probe (station S4; the deployed proof S6
# uses it to show a service's tap reaches nothing). The health responder runs
# it for GET /reach?<query> and returns its output.
#
#   probe-reach QUERY
#
# QUERY is a list of targets joined by &, each one of:
#   tcp=HOST:PORT   a TCP connect to HOST (an IPv4 or IPv6 literal) and PORT
#   gw=PORT         a TCP connect to this guest's own gateway (the host end of
#                   its tap, named by the ip= argument of the kernel command
#                   line) on PORT
#   dns=NAME        a lookup of NAME through the guest's resolver
# The caller names every target: this file holds no address and no host name.
# Every connect and lookup has a two or three second limit, at most eight
# targets are tried, and a target outside the characters an address or name
# uses is reported false without being tried. The answer is one JSON object,
#   {"schema":1,"tcp":{"HOST:PORT":true|false},"gw":{"PORT":...},"dns":{"NAME":...}}
# "true" means the connection or the lookup succeeded. Nothing is written.
query="${1:-}"
out_tcp="" out_gw="" out_dns=""
tried=0

add() { # SECTION KEY RESULT
	local item="\"$2\":$3"
	case "$1" in
	tcp) out_tcp="${out_tcp:+$out_tcp,}$item" ;;
	gw) out_gw="${out_gw:+$out_gw,}$item" ;;
	dns) out_dns="${out_dns:+$out_dns,}$item" ;;
	esac
}

connect() { # HOST PORT: 0 when the connection opened
	timeout 2 bash -c 'exec 3<>"/dev/tcp/$1/$2"' _ "$1" "$2" 2>/dev/null
}

gateway() {
	local p value
	for p in $(cat /proc/cmdline 2>/dev/null); do
		case "$p" in ip=*)
			value="${p#ip=}"
			# client:server:gateway:netmask:...
			printf '%s' "$value" | cut -d: -f3
			return
			;;
		esac
	done
}

# no pathname expansion of the split query (a * in it is a character, not a glob)
set -f
old_ifs="$IFS"
IFS='&'
# shellcheck disable=SC2086
set -- $query
IFS="$old_ifs"
for pair in "$@"; do
	[ "$tried" -ge 8 ] && break
	key="${pair%%=*}"
	val="${pair#*=}"
	case "$key" in
	tcp)
		tried=$((tried + 1))
		if printf '%s' "$val" | grep -Eq '^[0-9A-Fa-f.:]{2,45}:[0-9]{1,5}$'; then
			host="${val%:*}"
			port="${val##*:}"
			if connect "$host" "$port"; then add tcp "$val" true; else add tcp "$val" false; fi
		else
			add tcp "$(printf '%s' "$val" | tr -cd '0-9A-Za-z.:-')" false
		fi
		;;
	gw)
		tried=$((tried + 1))
		if printf '%s' "$val" | grep -Eq '^[0-9]{1,5}$'; then
			gw="$(gateway)"
			if [ -n "$gw" ] && connect "$gw" "$val"; then add gw "$val" true; else add gw "$val" false; fi
		else
			add gw "$(printf '%s' "$val" | tr -cd '0-9')" false
		fi
		;;
	dns)
		tried=$((tried + 1))
		# a name never starts with a dash (it would be taken for an option)
		if printf '%s' "$val" | grep -Eq '^[0-9A-Za-z][0-9A-Za-z.-]{0,252}$'; then
			if timeout 3 getent hosts -- "$val" >/dev/null 2>&1; then add dns "$val" true; else add dns "$val" false; fi
		else
			add dns "$(printf '%s' "$val" | tr -cd '0-9A-Za-z.-')" false
		fi
		;;
	esac
done
printf '{"schema":1,"tcp":{%s},"gw":{%s},"dns":{%s}}\n' "$out_tcp" "$out_gw" "$out_dns"

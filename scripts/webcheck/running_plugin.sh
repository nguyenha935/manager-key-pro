#!/usr/bin/env bash
# Cổng tĩnh: scripts/check-running-plugin trên các tệp maps dựng sẵn.
#
# Bước kiểm cuối của deploy-plugin từng đếm "(deleted)" trong maps. Từ CPA
# 8.0.31 plugin nạp từ bản shadow, nên phép đếm ấy luôn ra 0 mà không ai thấy (đo
# 2026-10-25). Mỗi ca dưới đây là một hình dạng maps thật, kèm mã thoát phải có.
set -Euo pipefail
cd "$(dirname "$0")/../.."

d=$(mktemp -d)
trap 'rm -rf "$d"' EXIT
live="$d/manager-key-pro.so"
printf 'mkp-thu' > "$live"
sha=$(sha256sum "$live" | cut -d' ' -f1)
h=${sha:0:32}
khac=00000000000000000000000000000000
shadow() { printf '7f0000000000-7f0000001000 r-xp 00000000 fd:00 4242 /tmp/cliproxy-pluginhost/pid-1/cliproxy-plugin-%s-%s.so\n' "$1" "$2"; }
goc() { printf '7f0000000000-7f0000001000 r-xp 00000000 fd:00 4242 %s%s\n' "$live" "${1:-}"; }

loi=0
n=0
# ca <tên> <mã thoát phải có> <sha mong đợi> <dòng maps>...
ca() {
	local ten=$1 muon=$2 want=$3 co
	shift 3
	printf '%s\n' "$@" > "$d/maps"
	MAPS="$d/maps" LIVE="$live" scripts/check-running-plugin "$want" >/dev/null 2>&1
	co=$?
	n=$((n + 1))
	if [ "$co" != "$muon" ]; then
		echo "   SAI: $ten — mã thoát $co, muốn $muon" >&2
		loi=1
	fi
}

ca "bản shadow khớp mã băm" 0 "$sha" "$(shadow manager-key-pro "$h")"
ca "bản shadow mang mã băm khác" 1 "$sha" "$(shadow manager-key-pro "$khac")"
ca "có cả bản cũ lẫn bản khớp" 0 "$sha" "$(shadow manager-key-pro "$khac")" "$(shadow manager-key-pro "$h")"
ca "chỉ có plugin khác mang cùng mã băm" 1 "$sha" "$(shadow plugin-khac "$h")"
ca "CPA cũ ánh xạ thẳng tệp đã deploy" 0 "$sha" "$(goc)"
ca "CPA cũ còn giữ bản đã bị thay" 1 "$sha" "$(goc ' (deleted)')"
ca "CPA cũ giữ cả bản đã bị thay lẫn tệp mới" 1 "$sha" "$(goc ' (deleted)')" "$(goc)"
ca "CPA cũ ánh xạ tệp nhưng tệp ở chỗ không phải bản đã deploy" 1 "${khac}${khac}" "$(goc)"
ca "không ánh xạ MKP nào" 1 "$sha" ""

if [ "$loi" != 0 ]; then
	echo "check-running-plugin sai" >&2
	exit 1
fi
echo "   $n ca đúng: bản shadow, CPA cũ, bản đã bị thay, không nạp"

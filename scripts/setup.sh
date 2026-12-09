#!/bin/sh
# Tether unified setup script (POSIX sh).
# Downloads the minimal artifact for the selected role, verifies SHA256SUMS,
# installs into ~/.tether/app with symlinks in ~/.local/bin, and execs the wizard.
set -eu

REPO="kheesu/Tether"
ROLE=""
HUB=""
VERSION=""
YES=0

usage() {
  cat <<'EOF'
Usage:
  setup.sh [--role hub|entry|join|node] [--hub URL] [--version vX.Y.Z] [--yes] [-- <wizard args...>]

Options:
  --role ROLE      Role to install: hub (hub + local node), entry (entry only),
                   join (standby entry), node (reverse node)
  --hub URL        Hub address for a reverse node (passed to the wizard with --role node)
  --version VER    Release to install (e.g. v0.11.0; default: latest)
  --yes, -y        Non-interactive (no questions, no animation)
  --               Pass the remaining arguments to tether-hub setup or tether-node setup

Environment:
  TETHER_RELEASE_BASE  Override the release download base URL (mirrors, local testing)
  NO_COLOR             Disable colours and animation
EOF
}

die() {
  printf '%s\n' "$1" >&2
  exit "${2:-1}"
}

# Parse setup.sh flags; stop at -- so remaining "$@" go verbatim to the wizard.
while [ $# -gt 0 ]; do
  case "$1" in
    --role)
      [ $# -ge 2 ] || die "[setup] error code=MISSING_VALUE: --role needs a value" 2
      ROLE="$2"
      shift 2
      ;;
    --role=*)
      ROLE="${1#--role=}"
      shift
      ;;
    --hub)
      [ $# -ge 2 ] || die "[setup] error code=MISSING_VALUE: --hub needs a value" 2
      HUB="$2"
      shift 2
      ;;
    --hub=*)
      HUB="${1#--hub=}"
      shift
      ;;
    --version)
      [ $# -ge 2 ] || die "[setup] error code=MISSING_VALUE: --version needs a value" 2
      VERSION="$2"
      shift 2
      ;;
    --version=*)
      VERSION="${1#--version=}"
      shift
      ;;
    --yes|-y)
      YES=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    --)
      shift
      break
      ;;
    *)
      die "[setup] error code=UNKNOWN_FLAG: unknown flag $1 (put wizard arguments after --)" 2
      ;;
  esac
done

# Detect platform (linux/darwin x amd64/arm64).
UNAME_S=$(uname -s)
case "$UNAME_S" in
  Linux)  OS="linux" ;;
  Darwin) OS="darwin" ;;
  *)      die "Unsupported system: $UNAME_S (on Windows use setup.ps1)" 1 ;;
esac

UNAME_M=$(uname -m)
case "$UNAME_M" in
  x86_64|amd64)  ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *)             die "Unsupported CPU architecture: $UNAME_M" 1 ;;
esac

# Terminal capabilities.
IS_TTY=0
if [ -t 1 ]; then
  IS_TTY=1
fi

HAS_TTY_IN=0
if [ -t 0 ] || ( : </dev/tty ) 2>/dev/null; then
  HAS_TTY_IN=1
fi

USE_ANIM=0
if [ "$IS_TTY" = 1 ] && [ -z "${NO_COLOR:-}" ] && [ "$YES" = 0 ]; then
  USE_ANIM=1
fi

# Choose role interactively when omitted.
if [ -z "$ROLE" ]; then
  if [ "$YES" = 1 ] || [ "$HAS_TTY_IN" = 0 ]; then
    die "[setup] error code=MISSING_FLAG: --role is required in non-interactive mode (hub|entry|join|node)" 2
  fi
  printf '\nWhat role will this machine play?\n'
  printf '  1) Hub + local node (recommended) — web UI for all machines; this one is a node too\n'
  printf '  2) Entry only                     — runs the entry without a local node\n'
  printf '  3) Standby entry of an existing hub — extra entry for availability, joins the roster\n'
  printf '  4) Reverse node                   — installs only the node, which connects back to a hub\n'
  while [ -z "$ROLE" ]; do
    printf 'Choose [1-4, default 1]: '
    if [ -t 0 ]; then
      IFS= read -r choice || die "Setup cancelled" 1
    else
      IFS= read -r choice </dev/tty || die "Setup cancelled" 1
    fi
    case "${choice:-1}" in
      1) ROLE="hub" ;;
      2) ROLE="entry" ;;
      3) ROLE="join" ;;
      4) ROLE="node" ;;
      *) printf 'Invalid choice; enter 1 to 4.\n' ;;
    esac
  done
fi

case "$ROLE" in
  hub)   ROLE_LABEL="hub + local node" ;;
  entry) ROLE_LABEL="entry only" ;;
  join)  ROLE_LABEL="standby entry" ;;
  node)  ROLE_LABEL="reverse node" ;;
  *)     die "[setup] error code=INVALID_ROLE: unsupported role $ROLE (hub|entry|join|node)" 2 ;;
esac

# Check required host tools.
if command -v curl >/dev/null 2>&1; then
  DL_TOOL="curl"
elif command -v wget >/dev/null 2>&1; then
  DL_TOOL="wget"
else
  die "Neither curl nor wget found; cannot download" 1
fi

if command -v sha256sum >/dev/null 2>&1; then
  SHA_TOOL="sha256sum"
elif command -v shasum >/dev/null 2>&1; then
  SHA_TOOL="shasum"
else
  die "Neither sha256sum nor shasum found; cannot verify downloads" 1
fi

if [ "$ROLE" != "node" ] && ! command -v tar >/dev/null 2>&1; then
  die "tar not found; cannot unpack the hub archive" 1
fi

download_file() {
  if [ "$DL_TOOL" = "curl" ]; then
    curl -fsSL -o "$2" "$1"
  else
    wget -qO "$2" "$1"
  fi
}

compute_sha256() {
  if [ "$SHA_TOOL" = "sha256sum" ]; then
    sha256sum "$1" | awk '{print tolower($1)}'
  else
    shasum -a 256 "$1" | awk '{print tolower($1)}'
  fi
}

lookup_sha256() {
  awk -v target="$2" '{
    f = $2
    sub(/^\*/, "", f)
    sub(/^\.\//, "", f)
    if (f == target) {
      print tolower($1)
      exit
    }
  }' "$1"
}

# BEGIN LOGO FRAMES
LOGO_FRAMES=12

print_logo_frame() {
  case "$1" in
    0)
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;123;129;143m⢀\033[38;2;246;178;146m⢸⣿\033[38;2;120;126;140m⡀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀\033[38;2;118;124;138m⣀\033[38;2;122;128;142m⠈\033[38;2;236;154;121m⢸⣿\033[38;2;117;123;137m⠱\033[38;2;109;115;129m⠄⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀\033[38;2;113;119;133m⡄\033[38;2;116;122;136m⠁⠀\033[38;2;224;128;94m⢸⣿\033[38;2;132;138;152m⡄\033[38;2;103;109;123m⠘\033[38;2;95;101;115m⡀⠀⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$2"
      printf '⠀⠀⠀⠀\033[38;2;107;113;127m⠠\033[38;2;108;114;128m⠂⠀\033[38;2;211;196;81m⢀\033[38;2;241;140;76m⣀\033[38;2;248;249;252m⣸⣿\033[38;2;164;170;192m⣤⢠⢨⡆⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$3"
      printf '⠀⠀\033[38;2;55;126;255m⠠\033[38;2;57;134;255m⣴\033[38;2;60;142;255m⣶\033[38;2;66;182;172m⣾\033[38;2;110;202;113m⠿\033[38;2;211;196;81m⠿\033[38;2;240;152;75m⠛\033[38;2;242;105;79m⠛\033[38;2;248;249;252m⢿\033[38;2;126;104;245m⣿\033[38;2;164;170;192m⡘⠙⡏⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$4"
      printf '⠀⠀⠀\033[38;2;56;129;255m⠉\033[38;2;107;113;127m⠈\033[38;2;109;115;129m⠃\033[38;2;114;120;134m⠠\033[38;2;115;121;135m⠄\033[38;2;120;126;140m⡀⠀\033[38;2;122;101;244m⠘\033[38;2;98;90;235m⣿\033[38;2;90;86;232m⣷\033[38;2;118;124;138m⢰\033[38;2;106;112;126m⠃⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;121;127;141m⠈\033[38;2;122;128;142m⠁\033[38;2;129;135;149m⠒\033[38;2;83;88;232m⠘\033[38;2;73;113;243m⣿\033[38;2;71;117;245m⣷⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;71;117;245m⠉⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      ;;
    1)
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;246;178;146m⢸⣿⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;126;132;146m⠚\033[38;2;236;154;121m⢸⣿\033[38;2;128;134;148m⠱⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀\033[38;2;124;130;144m⠊⠀\033[38;2;224;128;94m⢸⣿\033[38;2;90;96;110m⡄\033[38;2;128;134;148m⠲⠀⠀⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$2"
      printf '⠀⠀⠀⠀⠀\033[38;2;121;127;141m⠐\033[38;2;122;128;142m⠁⠀⠀\033[38;2;248;249;252m⣸⣿\033[38;2;164;170;192m⣆\033[38;2;81;87;101m⡀\033[38;2;128;134;148m⢰⠀⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$3"
      printf '⠀⠀⠀⠀\033[38;2;60;142;255m⢘\033[38;2;63;160;219m⣠\033[38;2;67;189;157m⣴\033[38;2;110;202;113m⣾\033[38;2;211;196;81m⡿\033[38;2;240;152;75m⠟\033[38;2;248;249;252m⠛\033[38;2;136;112;247m⢿\033[38;2;120;100;243m⣶\033[38;2;109;95;239m⣄\033[38;2;128;134;148m⠠⡀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$4"
      printf '⠀⠀\033[38;2;55;126;255m⢰\033[38;2;55;128;255m⣿\033[38;2;58;136;255m⠿\033[38;2;60;146;249m⣛\033[38;2;66;182;172m⡉\033[38;2;121;127;141m⢀⡀⠀⠀⠀\033[38;2;114;98;241m⠙\033[38;2;98;90;235m⠿\033[38;2;85;84;230m⣿\033[38;2;79;99;237m⣶\033[38;2;73;113;243m⣄\033[38;2;71;117;245m⡀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;123;129;143m⠉⠀\033[38;2;125;131;145m⠈⠁\033[38;2;82;92;233m⠘\033[38;2;73;113;243m⠻\033[38;2;71;117;245m⠟⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      ;;
    2)
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;246;178;146m⢸⣿⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;129;135;149m⠠\033[38;2;236;154;121m⢾⣿\033[38;2;125;131;145m⠈\033[38;2;124;130;144m⠂⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀\033[38;2;129;135;149m⢀⣾\033[38;2;224;128;94m⢹⣿⠀\033[38;2;122;128;142m⠈⠃\033[38;2;120;126;140m⡀⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$2"
      printf '⠀⠀⠀⠀⠀⠀\033[38;2;130;136;150m⢀⢄\033[38;2;164;170;192m⣶\033[38;2;248;249;252m⣾⣿\033[38;2;175;145;252m⡀⠀⠀\033[38;2;119;125;139m⠘\033[38;2;117;123;137m⢀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$3"
      printf '⠀⠀⠀⠀⠀⠀\033[38;2;130;136;150m⣤\033[38;2;89;203;120m⣺\033[38;2;150;200;100m⣿\033[38;2;239;187;73m⡿\033[38;2;248;249;252m⠛\033[38;2;150;124;249m⠻\033[38;2;126;104;245m⠿\033[38;2;112;96;240m⣶\033[38;2;101;91;236m⣦\033[38;2;87;85;231m⣬\033[38;2;80;95;235m⣅\033[38;2;74;110;242m⣀⠀⠀\033[0m  %s\033[K\n' "$4"
      printf '⠀⠀⠀⠀⠀\033[38;2;58;136;255m⣸\033[38;2;60;142;255m⣿\033[38;2;64;168;203m⡿\033[38;2;110;202;113m⠋⠀⠀\033[38;2;121;127;141m⢀⡀\033[38;2;118;124;138m⢀\033[38;2;98;90;235m⠭\033[38;2;85;84;230m⠛\033[38;2;76;106;240m⠿\033[38;2;71;117;245m⣿⠁⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀\033[38;2;55;126;255m⠺\033[38;2;55;128;255m⠟\033[38;2;58;137;255m⠓\033[38;2;127;133;147m⠒⠀\033[38;2;124;130;144m⠉\033[38;2;123;129;143m⠁⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      ;;
    3)
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;246;178;146m⣸⣿\033[38;2;122;128;142m⡀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;118;124;138m⡌\033[38;2;236;154;121m⢸⣿\033[38;2;121;127;141m⠈\033[38;2;116;122;136m⢠\033[38;2;115;121;135m⡀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀\033[38;2;98;104;118m⡀\033[38;2;106;112;126m⠂⠀\033[38;2;224;128;94m⢸⣿⠀⠀\033[38;2;111;117;131m⠐\033[38;2;110;116;130m⡄⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$2"
      printf '⠀⠀⠀⠀⠀\033[38;2;164;170;192m⡤⡅⡄⡄\033[38;2;248;249;252m⣼⣿\033[38;2;175;145;252m⣀\033[38;2;146;120;248m⣀\033[38;2;122;101;244m⡀⠀\033[38;2;105;111;125m⠆⠀⠀⠀⠀\033[0m  %s\033[K\n' "$3"
      printf '⠀⠀⠀⠀⠀\033[38;2;164;170;192m⢏⠇⠓⠃\033[38;2;191;198;87m⣿\033[38;2;248;249;252m⡟\033[38;2;170;141;252m⠛\033[38;2;146;120;248m⠛\033[38;2;120;100;243m⠿\033[38;2;106;94;238m⢿\033[38;2;93;88;233m⣿\033[38;2;80;95;235m⣿\033[38;2;73;113;243m⠇⠀⠀\033[0m  %s\033[K\n' "$4"
      printf '⠀⠀⠀⠀⠀\033[38;2;101;107;121m⠈\033[38;2;117;123;137m⢢\033[38;2;118;124;138m⡀\033[38;2;61;153;234m⢸\033[38;2;63;160;219m⣿\033[38;2;150;200;100m⠃⠀\033[38;2;116;122;136m⠠\033[38;2;115;121;135m⠄\033[38;2;108;114;128m⠘\033[38;2;106;112;126m⠁\033[38;2;71;117;245m⠈⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀\033[38;2;55;126;255m⢱\033[38;2;55;128;255m⣿\033[38;2;56;129;255m⡯\033[38;2;130;136;150m⠆\033[38;2;123;129;143m⠉⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;55;126;255m⠉⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      ;;
    4)
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;123;129;143m⢀\033[38;2;246;178;146m⢸⣿\033[38;2;120;126;140m⡀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀\033[38;2;118;124;138m⣀\033[38;2;122;128;142m⠈\033[38;2;236;154;121m⢸⣿\033[38;2;117;123;137m⠱\033[38;2;109;115;129m⠄⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀\033[38;2;112;118;132m⢀\033[38;2;114;120;134m⡄\033[38;2;117;123;137m⠁⠀\033[38;2;224;128;94m⢸⣿\033[38;2;132;138;152m⡄\033[38;2;103;109;123m⠘\033[38;2;95;101;115m⡀⠀⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$2"
      printf '⠀⠀⠀⠀\033[38;2;108;114;128m⠠\033[38;2;109;115;129m⠂⠀\033[38;2;164;170;192m⡀⢀\033[38;2;248;249;252m⢸⣿\033[38;2;160;132;250m⣠\033[38;2;120;100;243m⣤\033[38;2;98;90;235m⣬\033[38;2;79;99;237m⣤⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$3"
      printf '⠀⠀⠀\033[38;2;164;170;192m⢖⣸⡠⡇⠱⠚\033[38;2;242;105;79m⠚\033[38;2;248;249;252m⣿\033[38;2;171;199;94m⣯\033[38;2;120;100;243m⡛\033[38;2;98;90;235m⠛\033[38;2;79;99;237m⡟⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$4"
      printf '⠀⠀⠀\033[38;2;164;170;192m⠘\033[38;2;105;111;125m⠁\033[38;2;164;170;192m⠓⠀\033[38;2;118;124;138m⣄⠀⠀\033[38;2;110;202;113m⠘\033[38;2;64;168;203m⣿\033[38;2;61;153;234m⣇\033[38;2;118;124;138m⢸⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;123;129;143m⠈\033[38;2;125;131;145m⠁\033[38;2;130;136;150m⠰\033[38;2;58;137;255m⠼\033[38;2;55;126;255m⣿⡆⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;55;126;255m⠁⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      ;;
    5)
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;246;178;146m⢸⣿⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;126;132;146m⠚\033[38;2;236;154;121m⢸⣿\033[38;2;128;134;148m⠱⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀\033[38;2;124;130;144m⠊⠀\033[38;2;224;128;94m⢸⣿\033[38;2;90;96;110m⡄\033[38;2;128;134;148m⠢⠀⠀⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$2"
      printf '⠀⠀⠀⠀⠀\033[38;2;122;128;142m⠐\033[38;2;123;129;143m⠃⠀⠀\033[38;2;248;249;252m⢸⣿\033[38;2;242;105;79m⣆⠀\033[38;2;128;134;148m⢰⠀⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$3"
      printf '⠀⠀⠀⠀\033[38;2;164;170;192m⡘⢠⣀⢦⠚\033[38;2;242;105;79m⠏\033[38;2;248;249;252m⠻\033[38;2;211;196;81m⣿\033[38;2;130;201;107m⣶\033[38;2;69;204;126m⣄\033[38;2;128;134;148m⢠⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$4"
      printf '⠀⠀\033[38;2;164;170;192m⠈⢮⡙⠅⣃⠀⠀⠀⠀⠀\033[38;2;89;203;120m⠙\033[38;2;63;160;219m⢿\033[38;2;59;140;255m⣷\033[38;2;57;134;255m⣤\033[38;2;56;131;255m⡀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀\033[38;2;164;170;192m⠈⠀⠀⠀⠀\033[38;2;123;129;143m⠉⠁\033[38;2;124;130;144m⠈\033[38;2;125;131;145m⠉⠀\033[38;2;126;132;146m⠉\033[38;2;58;137;255m⠊\033[38;2;55;128;255m⠻\033[38;2;55;126;255m⠏⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      ;;
    6)
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;246;178;146m⢸⣿⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;129;135;149m⠠\033[38;2;236;154;121m⢾⣿\033[38;2;125;131;145m⠈\033[38;2;124;130;144m⠂⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;129;135;149m⣾\033[38;2;224;128;94m⢹⣿⠀\033[38;2;123;129;143m⠈\033[38;2;122;128;142m⠃\033[38;2;120;126;140m⡀⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$2"
      printf '⠀⠀⠀⠀⠀⠀⠀\033[38;2;74;110;242m⣤\033[38;2;109;95;239m⣶\033[38;2;248;249;252m⣼⣿\033[38;2;241;140;76m⣀⠀⠀\033[38;2;120;126;140m⠘\033[38;2;118;124;138m⢀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$3"
      printf '⠀⠀⠀⠀⠀⠀\033[38;2;131;137;151m⣤\033[38;2;76;106;240m⢫\033[38;2;112;96;240m⡙\033[38;2;175;145;252m⠯\033[38;2;248;249;252m⠛\033[38;2;240;176;74m⠿\033[38;2;171;199;94m⢿\033[38;2;69;204;126m⣶\033[38;2;65;175;188m⣦\033[38;2;60;146;249m⣌\033[38;2;58;137;255m⣁⠀⠀⠀\033[0m  %s\033[K\n' "$4"
      printf '⠀⠀⠀⠀⠀\033[38;2;164;170;192m⣠⡋⠦⠉⠀⠀⠀\033[38;2;121;127;141m⣀\033[38;2;120;126;140m⡀\033[38;2;64;168;203m⢉\033[38;2;59;140;255m⠿\033[38;2;57;132;255m⠿\033[38;2;55;126;255m⠿⠂⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀\033[38;2;164;170;192m⠈⠳⠋\033[38;2;127;133;147m⠐⠒⠀\033[38;2;124;130;144m⠉⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      ;;
    7)
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;246;178;146m⣸⣿\033[38;2;122;128;142m⡀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;118;124;138m⡌\033[38;2;236;154;121m⢸⣿\033[38;2;121;127;141m⠈\033[38;2;117;123;137m⢠\033[38;2;115;121;135m⡀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀\033[38;2;98;104;118m⡀\033[38;2;106;112;126m⠂⠀\033[38;2;224;128;94m⢸⣿⠀⠀\033[38;2;111;117;131m⠠\033[38;2;110;116;130m⡄⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$2"
      printf '⠀⠀⠀⠀\033[38;2;71;117;245m⢠\033[38;2;83;88;232m⣤\033[38;2;101;91;236m⣁\033[38;2;120;100;243m⣀\033[38;2;150;124;249m⣀\033[38;2;248;249;252m⣸⣿\033[38;2;242;116;78m⣀\033[38;2;239;187;73m⣀\033[38;2;150;200;100m⡀⠀\033[38;2;106;112;126m⠢⠀⠀⠀⠀\033[0m  %s\033[K\n' "$3"
      printf '⠀⠀⠀⠀\033[38;2;71;117;245m⠸\033[38;2;82;92;233m⢿\033[38;2;98;90;235m⠛\033[38;2;117;99;242m⠛\033[38;2;150;124;249m⠛\033[38;2;184;153;254m⠻\033[38;2;248;249;252m⠟\033[38;2;241;128;77m⠛\033[38;2;239;187;73m⠛\033[38;2;130;201;107m⠿\033[38;2;67;189;157m⠿\033[38;2;61;153;234m⢿\033[38;2;58;136;255m⣿\033[38;2;55;128;255m⡆⠀⠀\033[0m  %s\033[K\n' "$4"
      printf '⠀⠀⠀⠀⠀⠀\033[38;2;114;120;134m⠣\033[38;2;117;123;137m⡀\033[38;2;164;170;192m⠠⢯⡁⠀\033[38;2;120;126;140m⣀\033[38;2;114;120;134m⠠\033[38;2;112;118;132m⠂\033[38;2;107;113;127m⠉⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀\033[38;2;164;170;192m⠸⣽⣓\033[38;2;129;135;149m⠐\033[38;2;126;132;146m⠂\033[38;2;121;127;141m⠁⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      ;;
    8)
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;123;129;143m⢀\033[38;2;246;178;146m⢸⣿\033[38;2;120;126;140m⡀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀\033[38;2;118;124;138m⣀\033[38;2;122;128;142m⠈\033[38;2;236;154;121m⢸⣿\033[38;2;117;123;137m⠑\033[38;2;111;117;131m⠄⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀\033[38;2;112;118;132m⢀\033[38;2;114;120;134m⡄\033[38;2;117;123;137m⠁⠀\033[38;2;224;128;94m⢸⣿\033[38;2;132;138;152m⡄\033[38;2;104;110;124m⠘\033[38;2;96;102;116m⣀⠀⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$2"
      printf '⠀⠀⠀⠀\033[38;2;108;114;128m⠠\033[38;2;109;115;129m⠂⠀⠀\033[38;2;160;132;250m⣀\033[38;2;248;249;252m⣸⣿\033[38;2;240;152;75m⣤\033[38;2;150;200;100m⣤\033[38;2;65;175;188m⡬\033[38;2;58;137;255m⢤⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$3"
      printf '⠀⠀\033[38;2;73;113;243m⢰\033[38;2;80;95;235m⣶\033[38;2;90;86;232m⣶\033[38;2;104;93;237m⣿\033[38;2;117;99;242m⡿\033[38;2;136;112;247m⠿\033[38;2;160;132;250m⠛\033[38;2;184;153;254m⠛\033[38;2;248;249;252m⠿\033[38;2;240;152;75m⢛\033[38;2;150;200;100m⡛\033[38;2;65;175;188m⠛\033[38;2;58;136;255m⠿⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$4"
      printf '⠀⠀⠀\033[38;2;77;103;238m⠋\033[38;2;83;88;232m⠉\033[38;2;110;116;130m⠂\033[38;2;115;121;135m⠠\033[38;2;116;122;136m⠄\033[38;2;120;126;140m⡀⠀\033[38;2;164;170;192m⠈⡩⠕⡠\033[38;2;105;111;125m⠁⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;122;128;142m⠈⠀\033[38;2;129;135;149m⠒\033[38;2;164;170;192m⠐⣟⡽⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      ;;
    9)
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;246;178;146m⢸⣿⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;126;132;146m⠚\033[38;2;236;154;121m⢸⣿\033[38;2;128;134;148m⠱⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀\033[38;2;124;130;144m⠊⠀\033[38;2;224;128;94m⢸⣿\033[38;2;98;104;118m⡅\033[38;2;128;134;148m⠲⠀⠀⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$2"
      printf '⠀⠀⠀⠀⠀\033[38;2;122;128;142m⠐\033[38;2;123;129;143m⠃⠀⠀\033[38;2;248;249;252m⢸⣿\033[38;2;67;189;157m⣶⠀\033[38;2;128;134;148m⢰⠀⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$3"
      printf '⠀⠀⠀⠀\033[38;2;87;85;231m⣘\033[38;2;95;89;234m⣠\033[38;2;106;94;238m⣴\033[38;2;117;99;242m⣶\033[38;2;136;112;247m⠿\033[38;2;160;132;250m⠛\033[38;2;248;249;252m⠉\033[38;2;130;201;107m⠟\033[38;2;164;170;192m⣸\033[38;2;97;103;117m⢤\033[38;2;164;170;192m⡠\033[38;2;128;134;148m⡀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$4"
      printf '⠀⠀\033[38;2;71;117;245m⢲\033[38;2;73;113;243m⣿\033[38;2;79;99;237m⡿\033[38;2;87;85;231m⣟\033[38;2;101;91;236m⡋\033[38;2;117;99;242m⢁\033[38;2;122;128;142m⡀⠀⠀⠀\033[38;2;164;170;192m⠁⠜⢉⠦⣠⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀\033[38;2;71;117;245m⠉⠀⠀⠀⠀⠀⠀\033[38;2;124;130;144m⠉⠀\033[38;2;125;131;145m⠈⠁\033[38;2;164;170;192m⠑⠲⠁⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      ;;
    10)
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;246;178;146m⢸⣿⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;129;135;149m⠠\033[38;2;236;154;121m⢾⣿\033[38;2;125;131;145m⠈\033[38;2;124;130;144m⠂⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;129;135;149m⣦\033[38;2;224;128;94m⢹⣿⠀\033[38;2;122;128;142m⠈⠃\033[38;2;120;126;140m⡀⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$2"
      printf '⠀⠀⠀⠀⠀⠀⠀\033[38;2;130;136;150m⣄\033[38;2;65;175;188m⣦\033[38;2;248;249;252m⣼⣿\033[38;2;164;170;192m⢀⠀⠀\033[38;2;119;125;139m⠘\033[38;2;117;123;137m⢀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$3"
      printf '⠀⠀⠀⠀⠀⠀\033[38;2;131;137;151m⣤\033[38;2;117;99;242m⣊\033[38;2;126;104;245m⣽\033[38;2;146;120;248m⡿\033[38;2;248;249;252m⠃\033[38;2;164;170;192m⠚⢢⠧⡰\033[38;2;116;122;136m⡈\033[38;2;164;170;192m⣅⣀⠀⠀\033[0m  %s\033[K\n' "$4"
      printf '⠀⠀⠀⠀⠀\033[38;2;79;99;237m⣠\033[38;2;85;84;230m⣿\033[38;2;93;88;233m⡿\033[38;2;114;98;241m⠋⠀⠀\033[38;2;121;127;141m⢀⣀⠀\033[38;2;164;170;192m⡥⠘⢬⠏⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀\033[38;2;71;117;245m⠻⣿\033[38;2;79;99;237m⠏\033[38;2;128;134;148m⠒⠀\033[38;2;125;131;145m⠉\033[38;2;124;130;144m⠁⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      ;;
    11)
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;246;178;146m⣸⣿\033[38;2;122;128;142m⡀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;113;119;133m⡄\033[38;2;236;154;121m⢹⣿\033[38;2;121;127;141m⠈\033[38;2;116;122;136m⢠\033[38;2;115;121;135m⡀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀\033[38;2;98;104;118m⢀\033[38;2;105;111;125m⠊⠀\033[38;2;224;128;94m⢸⣿⠀⠀\033[38;2;111;117;131m⠐\033[38;2;110;116;130m⡄⠀⠀⠀⠀⠀\033[0m  %s\033[K\n' "$2"
      printf '⠀⠀⠀⠀⠀\033[38;2;58;136;255m⣠\033[38;2;64;168;203m⣁\033[38;2;110;202;113m⣀\033[38;2;239;187;73m⣀\033[38;2;248;249;252m⣼⣿\033[38;2;164;170;192m⢀⢀⠀\033[38;2;164;170;192m⡀⡆⠀⠀⠀⠀\033[0m  %s\033[K\n' "$3"
      printf '⠀⠀⠀⠀⠀\033[38;2;58;136;255m⢻\033[38;2;64;168;203m⠛\033[38;2;110;202;113m⠛\033[38;2;239;187;73m⠛\033[38;2;131;108;246m⣿\033[38;2;248;249;252m⡏\033[38;2;164;170;192m⠛⠺⠰⠃⡧⡽⠀⠀⠀\033[0m  %s\033[K\n' "$4"
      printf '⠀⠀⠀⠀⠀⠀\033[38;2;107;113;127m⠑\033[38;2;117;123;137m⡄\033[38;2;95;89;234m⢰⣿\033[38;2;109;95;239m⠇⠀⠀\033[38;2;116;122;136m⡤\033[38;2;108;114;128m⠘\033[38;2;106;112;126m⠁\033[38;2;164;170;192m⠁⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀\033[38;2;71;117;245m⢘\033[38;2;73;113;243m⣿\033[38;2;74;110;242m⣿\033[38;2;131;137;151m⠔\033[38;2;124;130;144m⠈\033[38;2;121;127;141m⠁⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      printf '⠀⠀⠀⠀⠀⠀⠀⠀\033[38;2;71;117;245m⠉⠉⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀\033[0m\033[K\n'
      ;;
  esac
}
# END LOGO FRAMES

TMP_DIR=$(mktemp -d)
DL_PID=""
CURSOR_HIDDEN=0

cleanup() {
  if [ -n "$DL_PID" ]; then
    kill "$DL_PID" 2>/dev/null || true
    wait "$DL_PID" 2>/dev/null || true
  fi
  if [ "$CURSOR_HIDDEN" = 1 ]; then
    printf '\033[?25h'
  fi
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT INT TERM

# Resolve release base URL and tag.
TAG=""
if [ -n "${TETHER_RELEASE_BASE:-}" ]; then
  BASE_URL="${TETHER_RELEASE_BASE%/}"
  if [ -n "$VERSION" ]; then
    case "$VERSION" in
      v*) TAG="$VERSION" ;;
      *)  TAG="v$VERSION" ;;
    esac
  fi
elif [ -n "$VERSION" ]; then
  case "$VERSION" in
    v*) TAG="$VERSION" ;;
    *)  TAG="v$VERSION" ;;
  esac
  BASE_URL="https://github.com/$REPO/releases/download/$TAG"
else
  # Resolve latest release tag via redirect to avoid GitHub API rate limits.
  if [ "$DL_TOOL" = "curl" ]; then
    FINAL_URL=$(curl -fsSL -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest") || die "Cannot find the latest release" 1
    case "$FINAL_URL" in
      */releases/tag/*)
        TAG="${FINAL_URL##*/}"
        BASE_URL="https://github.com/$REPO/releases/download/$TAG"
        ;;
      *)
        BASE_URL="https://github.com/$REPO/releases/latest/download"
        ;;
    esac
  else
    BASE_URL="https://github.com/$REPO/releases/latest/download"
  fi
fi

# Fetch SHA256SUMS first.
SUMS_FILE="$TMP_DIR/SHA256SUMS"
download_file "$BASE_URL/SHA256SUMS" "$SUMS_FILE" || die "Failed to download $BASE_URL/SHA256SUMS" 1

# Determine asset filename for this role.
if [ "$ROLE" = "node" ]; then
  ASSET="tether-node_${OS}_${ARCH}"
else
  if [ -n "$TAG" ]; then
    VER="${TAG#v}"
    ASSET="tether_${VER}_${OS}_${ARCH}.tar.gz"
  else
    ASSET=$(awk -v suffix="_${OS}_${ARCH}.tar.gz" '{
      f = $2
      sub(/^\*/, "", f)
      sub(/^\.\//, "", f)
      if (index(f, "tether_") == 1 && substr(f, length(f) - length(suffix) + 1) == suffix) {
        print f
        exit
      }
    }' "$SUMS_FILE")
    [ -n "$ASSET" ] || die "No hub archive for ${OS}/${ARCH} in SHA256SUMS" 1
    VER="${ASSET#tether_}"
    VER="${VER%_${OS}_${ARCH}.tar.gz}"
    TAG="v$VER"
  fi
fi

DISPLAY_VER="${TAG:-latest}"
EXPECTED_SHA=$(lookup_sha256 "$SUMS_FILE" "$ASSET")
[ -n "$EXPECTED_SHA" ] || die "No checksum for $ASSET in SHA256SUMS" 1

ASSET_PATH="$TMP_DIR/$ASSET"
DL_ERR="$TMP_DIR/dl.err"

if [ "$USE_ANIM" = 1 ]; then
  TITLE_LINE=$(printf '\033[1mTether setup\033[0m \033[2m%s\033[0m' "$DISPLAY_VER")
  META_LINE=$(printf '\033[2m%s/%s · role: %s\033[0m' "$OS" "$ARCH" "$ROLE_LABEL")
  SPIN_LINE=$(printf '\033[38;2;227;143;115m↻\033[0m \033[2mDownloading %s…\033[0m' "$ASSET")

  printf '\033[?25l'
  CURSOR_HIDDEN=1
  download_file "$BASE_URL/$ASSET" "$ASSET_PATH" 2>"$DL_ERR" &
  DL_PID=$!

  frame=0
  first=1
  while kill -0 "$DL_PID" 2>/dev/null; do
    if [ "$first" = 0 ]; then
      printf '\033[9A'
    fi
    print_logo_frame "$frame" "$TITLE_LINE" "$META_LINE" "$SPIN_LINE"
    first=0
    frame=$(( (frame + 1) % LOGO_FRAMES ))
    sleep 0.1
  done

  dl_rc=0
  wait "$DL_PID" || dl_rc=$?
  DL_PID=""

  if [ "$first" = 0 ]; then
    printf '\033[9A'
  fi
  if [ "$dl_rc" = 0 ]; then
    DONE_LINE=$(printf '\033[32m✓\033[0m \033[2mDownloaded %s\033[0m' "$ASSET")
    print_logo_frame 0 "$TITLE_LINE" "$META_LINE" "$DONE_LINE"
  else
    FAIL_LINE=$(printf '\033[31m✗\033[0m Download failed: %s' "$ASSET")
    print_logo_frame 0 "$TITLE_LINE" "$META_LINE" "$FAIL_LINE"
  fi
  printf '\033[?25h'
  CURSOR_HIDDEN=0

  if [ "$dl_rc" != 0 ]; then
    cat "$DL_ERR" >&2
    die "Failed to download $ASSET" 1
  fi
else
  printf '[setup] version=%s platform=%s/%s role=%s\n' "$DISPLAY_VER" "$OS" "$ARCH" "$ROLE"
  printf '[setup] downloading %s\n' "$ASSET"
  download_file "$BASE_URL/$ASSET" "$ASSET_PATH" || die "Failed to download $ASSET" 1
fi

# Verify SHA256 checksum.
ACTUAL_SHA=$(compute_sha256 "$ASSET_PATH")
if [ "$ACTUAL_SHA" != "$EXPECTED_SHA" ]; then
  rm -f "$ASSET_PATH"
  die "SHA256SUMS mismatch for $ASSET: expected $EXPECTED_SHA, got $ACTUAL_SHA" 1
fi

if [ "$USE_ANIM" = 1 ]; then
  printf '\033[32m✓\033[0m  SHA256SUMS verified \033[2m(%s)\033[0m\n' "$ASSET"
else
  printf '[setup] sha256 ok: %s (%s)\n' "$ASSET" "$ACTUAL_SHA"
fi

# Install into ~/.tether/app and symlink into ~/.local/bin.
APP_DIR="$HOME/.tether/app"
BIN_DIR="$HOME/.local/bin"
mkdir -p "$HOME/.tether" "$BIN_DIR"

if [ "$ROLE" = "node" ]; then
  mkdir -p "$APP_DIR"
  STAGE_BIN="$APP_DIR/.tether-node.tmp.$$"
  cp "$ASSET_PATH" "$STAGE_BIN"
  chmod 755 "$STAGE_BIN"
  mv -f "$STAGE_BIN" "$APP_DIR/tether-node"
  ln -sf "$APP_DIR/tether-node" "$BIN_DIR/tether-node"
  TARGET="$APP_DIR/tether-node"
  INSTALLED_MSG="$BIN_DIR/tether-node"
else
  STAGE_DIR="$HOME/.tether/.app-stage-$$"
  OLD_DIR="$HOME/.tether/.app-old-$$"
  rm -rf "$STAGE_DIR" "$OLD_DIR"
  mkdir -p "$STAGE_DIR"
  tar -xzf "$ASSET_PATH" -C "$STAGE_DIR"
  if [ -d "$STAGE_DIR/tether_${OS}_${ARCH}" ]; then
    EXTRACTED="$STAGE_DIR/tether_${OS}_${ARCH}"
  else
    EXTRACTED="$STAGE_DIR"
  fi
  [ -f "$EXTRACTED/tether-hub" ] || die "tether-hub not found in the archive" 1
  if [ -e "$APP_DIR" ]; then
    mv "$APP_DIR" "$OLD_DIR"
  fi
  if ! mv "$EXTRACTED" "$APP_DIR"; then
    if [ -e "$OLD_DIR" ]; then
      mv "$OLD_DIR" "$APP_DIR" || true
    fi
    rm -rf "$STAGE_DIR"
    die "Failed to replace $APP_DIR" 1
  fi
  rm -rf "$OLD_DIR" "$STAGE_DIR"
  chmod 755 "$APP_DIR/tether-hub"
  ln -sf "$APP_DIR/tether-hub" "$BIN_DIR/tether-hub"
  INSTALLED_MSG="$BIN_DIR/tether-hub"
  if [ -f "$APP_DIR/tether-node" ]; then
    chmod 755 "$APP_DIR/tether-node"
    ln -sf "$APP_DIR/tether-node" "$BIN_DIR/tether-node"
    INSTALLED_MSG="$BIN_DIR/tether-hub、$BIN_DIR/tether-node"
  fi
  TARGET="$APP_DIR/tether-hub"
fi

if [ "$USE_ANIM" = 1 ]; then
  printf '\033[32m✓\033[0m  Installed to %s\n' "$INSTALLED_MSG"
else
  printf '[setup] installed %s\n' "$INSTALLED_MSG"
fi

case ":${PATH:-}:" in
  *":$BIN_DIR:"*) ;;
  *)
    if [ "$USE_ANIM" = 1 ]; then
      printf '\033[33m▲\033[0m  Note: %s is not on PATH; add it in your shell profile to run the commands directly\n' "$BIN_DIR"
    else
      printf '[setup] note: %s is not in PATH\n' "$BIN_DIR"
    fi
    ;;
esac

# Clean up temp dir before exec replaces this process.
trap - EXIT INT TERM
rm -rf "$TMP_DIR"

# Prepend setup subcommand and parsed flags while preserving forwarded "$@" args.
if [ "$ROLE" = "node" ]; then
  if [ "$YES" = 1 ]; then
    set -- --yes "$@"
  fi
  if [ -n "$HUB" ]; then
    set -- --hub "$HUB" "$@"
  fi
  set -- setup "$@"
else
  if [ "$YES" = 1 ]; then
    set -- --yes "$@"
  fi
  set -- setup --role "$ROLE" "$@"
fi

if [ "$YES" = 0 ] && [ ! -t 0 ] && [ "$HAS_TTY_IN" = 1 ]; then
  exec "$TARGET" "$@" </dev/tty
else
  exec "$TARGET" "$@"
fi

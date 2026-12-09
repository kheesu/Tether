# Tether Windows reverse node setup script.
# Downloads tether-node_windows_<arch>.exe, verifies SHA256SUMS, installs into
# %LOCALAPPDATA%\Tether\bin, updates user PATH, and launches `tether-node setup`.
# Runs as `irm …/setup.ps1 | iex`, so keep it free of a UTF-8 BOM (a BOM before
# param() makes iex fail) and never call `exit`, which would close the caller's shell.
param(
  [string]$Hub = $env:TETHER_HUB,
  [string]$Version = $env:TETHER_VERSION,
  [switch]$Yes = ($env:TETHER_YES -eq "1" -or $env:TETHER_YES -eq "true")
)

$ErrorActionPreference = "Stop"
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$Repo = "kheesu/Tether"

# Detect CPU architecture (amd64 / arm64).
$Arch = $null
try {
  switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()) {
    "X64"   { $Arch = "amd64" }
    "Arm64" { $Arch = "arm64" }
  }
} catch {}
if (-not $Arch) {
  switch ($env:PROCESSOR_ARCHITECTURE) {
    "AMD64" { $Arch = "amd64" }
    "ARM64" { $Arch = "arm64" }
  }
}
if (-not $Arch) {
  throw "Unsupported Windows architecture: $env:PROCESSOR_ARCHITECTURE"
}

$UseAnim = (-not [Console]::IsOutputRedirected) -and (-not $env:NO_COLOR) -and (-not $Yes)

# BEGIN LOGO FRAMES
$script:Esc = [char]27
$script:LogoFrames = @(
  @(
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;123;129;143m⢀${script:Esc}[38;2;246;178;146m⢸⣿${script:Esc}[38;2;120;126;140m⡀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;118;124;138m⣀${script:Esc}[38;2;122;128;142m⠈${script:Esc}[38;2;236;154;121m⢸⣿${script:Esc}[38;2;117;123;137m⠱${script:Esc}[38;2;109;115;129m⠄⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;113;119;133m⡄${script:Esc}[38;2;116;122;136m⠁⠀${script:Esc}[38;2;224;128;94m⢸⣿${script:Esc}[38;2;132;138;152m⡄${script:Esc}[38;2;103;109;123m⠘${script:Esc}[38;2;95;101;115m⡀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀${script:Esc}[38;2;107;113;127m⠠${script:Esc}[38;2;108;114;128m⠂⠀${script:Esc}[38;2;211;196;81m⢀${script:Esc}[38;2;241;140;76m⣀${script:Esc}[38;2;248;249;252m⣸⣿${script:Esc}[38;2;164;170;192m⣤⢠⢨⡆⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀${script:Esc}[38;2;55;126;255m⠠${script:Esc}[38;2;57;134;255m⣴${script:Esc}[38;2;60;142;255m⣶${script:Esc}[38;2;66;182;172m⣾${script:Esc}[38;2;110;202;113m⠿${script:Esc}[38;2;211;196;81m⠿${script:Esc}[38;2;240;152;75m⠛${script:Esc}[38;2;242;105;79m⠛${script:Esc}[38;2;248;249;252m⢿${script:Esc}[38;2;126;104;245m⣿${script:Esc}[38;2;164;170;192m⡘⠙⡏⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀${script:Esc}[38;2;56;129;255m⠉${script:Esc}[38;2;107;113;127m⠈${script:Esc}[38;2;109;115;129m⠃${script:Esc}[38;2;114;120;134m⠠${script:Esc}[38;2;115;121;135m⠄${script:Esc}[38;2;120;126;140m⡀⠀${script:Esc}[38;2;122;101;244m⠘${script:Esc}[38;2;98;90;235m⣿${script:Esc}[38;2;90;86;232m⣷${script:Esc}[38;2;118;124;138m⢰${script:Esc}[38;2;106;112;126m⠃⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;121;127;141m⠈${script:Esc}[38;2;122;128;142m⠁${script:Esc}[38;2;129;135;149m⠒${script:Esc}[38;2;83;88;232m⠘${script:Esc}[38;2;73;113;243m⣿${script:Esc}[38;2;71;117;245m⣷⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;71;117;245m⠉⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m"
  ),
  @(
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;246;178;146m⢸⣿⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;126;132;146m⠚${script:Esc}[38;2;236;154;121m⢸⣿${script:Esc}[38;2;128;134;148m⠱⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;124;130;144m⠊⠀${script:Esc}[38;2;224;128;94m⢸⣿${script:Esc}[38;2;90;96;110m⡄${script:Esc}[38;2;128;134;148m⠲⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;121;127;141m⠐${script:Esc}[38;2;122;128;142m⠁⠀⠀${script:Esc}[38;2;248;249;252m⣸⣿${script:Esc}[38;2;164;170;192m⣆${script:Esc}[38;2;81;87;101m⡀${script:Esc}[38;2;128;134;148m⢰⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀${script:Esc}[38;2;60;142;255m⢘${script:Esc}[38;2;63;160;219m⣠${script:Esc}[38;2;67;189;157m⣴${script:Esc}[38;2;110;202;113m⣾${script:Esc}[38;2;211;196;81m⡿${script:Esc}[38;2;240;152;75m⠟${script:Esc}[38;2;248;249;252m⠛${script:Esc}[38;2;136;112;247m⢿${script:Esc}[38;2;120;100;243m⣶${script:Esc}[38;2;109;95;239m⣄${script:Esc}[38;2;128;134;148m⠠⡀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀${script:Esc}[38;2;55;126;255m⢰${script:Esc}[38;2;55;128;255m⣿${script:Esc}[38;2;58;136;255m⠿${script:Esc}[38;2;60;146;249m⣛${script:Esc}[38;2;66;182;172m⡉${script:Esc}[38;2;121;127;141m⢀⡀⠀⠀⠀${script:Esc}[38;2;114;98;241m⠙${script:Esc}[38;2;98;90;235m⠿${script:Esc}[38;2;85;84;230m⣿${script:Esc}[38;2;79;99;237m⣶${script:Esc}[38;2;73;113;243m⣄${script:Esc}[38;2;71;117;245m⡀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;123;129;143m⠉⠀${script:Esc}[38;2;125;131;145m⠈⠁${script:Esc}[38;2;82;92;233m⠘${script:Esc}[38;2;73;113;243m⠻${script:Esc}[38;2;71;117;245m⠟⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀"
  ),
  @(
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;246;178;146m⢸⣿⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;129;135;149m⠠${script:Esc}[38;2;236;154;121m⢾⣿${script:Esc}[38;2;125;131;145m⠈${script:Esc}[38;2;124;130;144m⠂⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;129;135;149m⢀⣾${script:Esc}[38;2;224;128;94m⢹⣿⠀${script:Esc}[38;2;122;128;142m⠈⠃${script:Esc}[38;2;120;126;140m⡀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;130;136;150m⢀⢄${script:Esc}[38;2;164;170;192m⣶${script:Esc}[38;2;248;249;252m⣾⣿${script:Esc}[38;2;175;145;252m⡀⠀⠀${script:Esc}[38;2;119;125;139m⠘${script:Esc}[38;2;117;123;137m⢀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;130;136;150m⣤${script:Esc}[38;2;89;203;120m⣺${script:Esc}[38;2;150;200;100m⣿${script:Esc}[38;2;239;187;73m⡿${script:Esc}[38;2;248;249;252m⠛${script:Esc}[38;2;150;124;249m⠻${script:Esc}[38;2;126;104;245m⠿${script:Esc}[38;2;112;96;240m⣶${script:Esc}[38;2;101;91;236m⣦${script:Esc}[38;2;87;85;231m⣬${script:Esc}[38;2;80;95;235m⣅${script:Esc}[38;2;74;110;242m⣀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;58;136;255m⣸${script:Esc}[38;2;60;142;255m⣿${script:Esc}[38;2;64;168;203m⡿${script:Esc}[38;2;110;202;113m⠋⠀⠀${script:Esc}[38;2;121;127;141m⢀⡀${script:Esc}[38;2;118;124;138m⢀${script:Esc}[38;2;98;90;235m⠭${script:Esc}[38;2;85;84;230m⠛${script:Esc}[38;2;76;106;240m⠿${script:Esc}[38;2;71;117;245m⣿⠁⠀${script:Esc}[0m",
    "⠀⠀⠀⠀${script:Esc}[38;2;55;126;255m⠺${script:Esc}[38;2;55;128;255m⠟${script:Esc}[38;2;58;137;255m⠓${script:Esc}[38;2;127;133;147m⠒⠀${script:Esc}[38;2;124;130;144m⠉${script:Esc}[38;2;123;129;143m⠁⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀"
  ),
  @(
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;246;178;146m⣸⣿${script:Esc}[38;2;122;128;142m⡀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;118;124;138m⡌${script:Esc}[38;2;236;154;121m⢸⣿${script:Esc}[38;2;121;127;141m⠈${script:Esc}[38;2;116;122;136m⢠${script:Esc}[38;2;115;121;135m⡀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;98;104;118m⡀${script:Esc}[38;2;106;112;126m⠂⠀${script:Esc}[38;2;224;128;94m⢸⣿⠀⠀${script:Esc}[38;2;111;117;131m⠐${script:Esc}[38;2;110;116;130m⡄⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;164;170;192m⡤⡅⡄⡄${script:Esc}[38;2;248;249;252m⣼⣿${script:Esc}[38;2;175;145;252m⣀${script:Esc}[38;2;146;120;248m⣀${script:Esc}[38;2;122;101;244m⡀⠀${script:Esc}[38;2;105;111;125m⠆⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;164;170;192m⢏⠇⠓⠃${script:Esc}[38;2;191;198;87m⣿${script:Esc}[38;2;248;249;252m⡟${script:Esc}[38;2;170;141;252m⠛${script:Esc}[38;2;146;120;248m⠛${script:Esc}[38;2;120;100;243m⠿${script:Esc}[38;2;106;94;238m⢿${script:Esc}[38;2;93;88;233m⣿${script:Esc}[38;2;80;95;235m⣿${script:Esc}[38;2;73;113;243m⠇⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;101;107;121m⠈${script:Esc}[38;2;117;123;137m⢢${script:Esc}[38;2;118;124;138m⡀${script:Esc}[38;2;61;153;234m⢸${script:Esc}[38;2;63;160;219m⣿${script:Esc}[38;2;150;200;100m⠃⠀${script:Esc}[38;2;116;122;136m⠠${script:Esc}[38;2;115;121;135m⠄${script:Esc}[38;2;108;114;128m⠘${script:Esc}[38;2;106;112;126m⠁${script:Esc}[38;2;71;117;245m⠈⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;55;126;255m⢱${script:Esc}[38;2;55;128;255m⣿${script:Esc}[38;2;56;129;255m⡯${script:Esc}[38;2;130;136;150m⠆${script:Esc}[38;2;123;129;143m⠉⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;55;126;255m⠉⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m"
  ),
  @(
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;123;129;143m⢀${script:Esc}[38;2;246;178;146m⢸⣿${script:Esc}[38;2;120;126;140m⡀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;118;124;138m⣀${script:Esc}[38;2;122;128;142m⠈${script:Esc}[38;2;236;154;121m⢸⣿${script:Esc}[38;2;117;123;137m⠱${script:Esc}[38;2;109;115;129m⠄⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;112;118;132m⢀${script:Esc}[38;2;114;120;134m⡄${script:Esc}[38;2;117;123;137m⠁⠀${script:Esc}[38;2;224;128;94m⢸⣿${script:Esc}[38;2;132;138;152m⡄${script:Esc}[38;2;103;109;123m⠘${script:Esc}[38;2;95;101;115m⡀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀${script:Esc}[38;2;108;114;128m⠠${script:Esc}[38;2;109;115;129m⠂⠀${script:Esc}[38;2;164;170;192m⡀⢀${script:Esc}[38;2;248;249;252m⢸⣿${script:Esc}[38;2;160;132;250m⣠${script:Esc}[38;2;120;100;243m⣤${script:Esc}[38;2;98;90;235m⣬${script:Esc}[38;2;79;99;237m⣤⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀${script:Esc}[38;2;164;170;192m⢖⣸⡠⡇⠱⠚${script:Esc}[38;2;242;105;79m⠚${script:Esc}[38;2;248;249;252m⣿${script:Esc}[38;2;171;199;94m⣯${script:Esc}[38;2;120;100;243m⡛${script:Esc}[38;2;98;90;235m⠛${script:Esc}[38;2;79;99;237m⡟⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀${script:Esc}[38;2;164;170;192m⠘${script:Esc}[38;2;105;111;125m⠁${script:Esc}[38;2;164;170;192m⠓⠀${script:Esc}[38;2;118;124;138m⣄⠀⠀${script:Esc}[38;2;110;202;113m⠘${script:Esc}[38;2;64;168;203m⣿${script:Esc}[38;2;61;153;234m⣇${script:Esc}[38;2;118;124;138m⢸⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;123;129;143m⠈${script:Esc}[38;2;125;131;145m⠁${script:Esc}[38;2;130;136;150m⠰${script:Esc}[38;2;58;137;255m⠼${script:Esc}[38;2;55;126;255m⣿⡆⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;55;126;255m⠁⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m"
  ),
  @(
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;246;178;146m⢸⣿⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;126;132;146m⠚${script:Esc}[38;2;236;154;121m⢸⣿${script:Esc}[38;2;128;134;148m⠱⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;124;130;144m⠊⠀${script:Esc}[38;2;224;128;94m⢸⣿${script:Esc}[38;2;90;96;110m⡄${script:Esc}[38;2;128;134;148m⠢⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;122;128;142m⠐${script:Esc}[38;2;123;129;143m⠃⠀⠀${script:Esc}[38;2;248;249;252m⢸⣿${script:Esc}[38;2;242;105;79m⣆⠀${script:Esc}[38;2;128;134;148m⢰⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀${script:Esc}[38;2;164;170;192m⡘⢠⣀⢦⠚${script:Esc}[38;2;242;105;79m⠏${script:Esc}[38;2;248;249;252m⠻${script:Esc}[38;2;211;196;81m⣿${script:Esc}[38;2;130;201;107m⣶${script:Esc}[38;2;69;204;126m⣄${script:Esc}[38;2;128;134;148m⢠⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀${script:Esc}[38;2;164;170;192m⠈⢮⡙⠅⣃⠀⠀⠀⠀⠀${script:Esc}[38;2;89;203;120m⠙${script:Esc}[38;2;63;160;219m⢿${script:Esc}[38;2;59;140;255m⣷${script:Esc}[38;2;57;134;255m⣤${script:Esc}[38;2;56;131;255m⡀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀${script:Esc}[38;2;164;170;192m⠈⠀⠀⠀⠀${script:Esc}[38;2;123;129;143m⠉⠁${script:Esc}[38;2;124;130;144m⠈${script:Esc}[38;2;125;131;145m⠉⠀${script:Esc}[38;2;126;132;146m⠉${script:Esc}[38;2;58;137;255m⠊${script:Esc}[38;2;55;128;255m⠻${script:Esc}[38;2;55;126;255m⠏⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀"
  ),
  @(
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;246;178;146m⢸⣿⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;129;135;149m⠠${script:Esc}[38;2;236;154;121m⢾⣿${script:Esc}[38;2;125;131;145m⠈${script:Esc}[38;2;124;130;144m⠂⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;129;135;149m⣾${script:Esc}[38;2;224;128;94m⢹⣿⠀${script:Esc}[38;2;123;129;143m⠈${script:Esc}[38;2;122;128;142m⠃${script:Esc}[38;2;120;126;140m⡀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;74;110;242m⣤${script:Esc}[38;2;109;95;239m⣶${script:Esc}[38;2;248;249;252m⣼⣿${script:Esc}[38;2;241;140;76m⣀⠀⠀${script:Esc}[38;2;120;126;140m⠘${script:Esc}[38;2;118;124;138m⢀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;131;137;151m⣤${script:Esc}[38;2;76;106;240m⢫${script:Esc}[38;2;112;96;240m⡙${script:Esc}[38;2;175;145;252m⠯${script:Esc}[38;2;248;249;252m⠛${script:Esc}[38;2;240;176;74m⠿${script:Esc}[38;2;171;199;94m⢿${script:Esc}[38;2;69;204;126m⣶${script:Esc}[38;2;65;175;188m⣦${script:Esc}[38;2;60;146;249m⣌${script:Esc}[38;2;58;137;255m⣁⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;164;170;192m⣠⡋⠦⠉⠀⠀⠀${script:Esc}[38;2;121;127;141m⣀${script:Esc}[38;2;120;126;140m⡀${script:Esc}[38;2;64;168;203m⢉${script:Esc}[38;2;59;140;255m⠿${script:Esc}[38;2;57;132;255m⠿${script:Esc}[38;2;55;126;255m⠿⠂⠀${script:Esc}[0m",
    "⠀⠀⠀⠀${script:Esc}[38;2;164;170;192m⠈⠳⠋${script:Esc}[38;2;127;133;147m⠐⠒⠀${script:Esc}[38;2;124;130;144m⠉⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀"
  ),
  @(
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;246;178;146m⣸⣿${script:Esc}[38;2;122;128;142m⡀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;118;124;138m⡌${script:Esc}[38;2;236;154;121m⢸⣿${script:Esc}[38;2;121;127;141m⠈${script:Esc}[38;2;117;123;137m⢠${script:Esc}[38;2;115;121;135m⡀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;98;104;118m⡀${script:Esc}[38;2;106;112;126m⠂⠀${script:Esc}[38;2;224;128;94m⢸⣿⠀⠀${script:Esc}[38;2;111;117;131m⠠${script:Esc}[38;2;110;116;130m⡄⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀${script:Esc}[38;2;71;117;245m⢠${script:Esc}[38;2;83;88;232m⣤${script:Esc}[38;2;101;91;236m⣁${script:Esc}[38;2;120;100;243m⣀${script:Esc}[38;2;150;124;249m⣀${script:Esc}[38;2;248;249;252m⣸⣿${script:Esc}[38;2;242;116;78m⣀${script:Esc}[38;2;239;187;73m⣀${script:Esc}[38;2;150;200;100m⡀⠀${script:Esc}[38;2;106;112;126m⠢⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀${script:Esc}[38;2;71;117;245m⠸${script:Esc}[38;2;82;92;233m⢿${script:Esc}[38;2;98;90;235m⠛${script:Esc}[38;2;117;99;242m⠛${script:Esc}[38;2;150;124;249m⠛${script:Esc}[38;2;184;153;254m⠻${script:Esc}[38;2;248;249;252m⠟${script:Esc}[38;2;241;128;77m⠛${script:Esc}[38;2;239;187;73m⠛${script:Esc}[38;2;130;201;107m⠿${script:Esc}[38;2;67;189;157m⠿${script:Esc}[38;2;61;153;234m⢿${script:Esc}[38;2;58;136;255m⣿${script:Esc}[38;2;55;128;255m⡆⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;114;120;134m⠣${script:Esc}[38;2;117;123;137m⡀${script:Esc}[38;2;164;170;192m⠠⢯⡁⠀${script:Esc}[38;2;120;126;140m⣀${script:Esc}[38;2;114;120;134m⠠${script:Esc}[38;2;112;118;132m⠂${script:Esc}[38;2;107;113;127m⠉⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;164;170;192m⠸⣽⣓${script:Esc}[38;2;129;135;149m⠐${script:Esc}[38;2;126;132;146m⠂${script:Esc}[38;2;121;127;141m⠁⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀"
  ),
  @(
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;123;129;143m⢀${script:Esc}[38;2;246;178;146m⢸⣿${script:Esc}[38;2;120;126;140m⡀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;118;124;138m⣀${script:Esc}[38;2;122;128;142m⠈${script:Esc}[38;2;236;154;121m⢸⣿${script:Esc}[38;2;117;123;137m⠑${script:Esc}[38;2;111;117;131m⠄⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;112;118;132m⢀${script:Esc}[38;2;114;120;134m⡄${script:Esc}[38;2;117;123;137m⠁⠀${script:Esc}[38;2;224;128;94m⢸⣿${script:Esc}[38;2;132;138;152m⡄${script:Esc}[38;2;104;110;124m⠘${script:Esc}[38;2;96;102;116m⣀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀${script:Esc}[38;2;108;114;128m⠠${script:Esc}[38;2;109;115;129m⠂⠀⠀${script:Esc}[38;2;160;132;250m⣀${script:Esc}[38;2;248;249;252m⣸⣿${script:Esc}[38;2;240;152;75m⣤${script:Esc}[38;2;150;200;100m⣤${script:Esc}[38;2;65;175;188m⡬${script:Esc}[38;2;58;137;255m⢤⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀${script:Esc}[38;2;73;113;243m⢰${script:Esc}[38;2;80;95;235m⣶${script:Esc}[38;2;90;86;232m⣶${script:Esc}[38;2;104;93;237m⣿${script:Esc}[38;2;117;99;242m⡿${script:Esc}[38;2;136;112;247m⠿${script:Esc}[38;2;160;132;250m⠛${script:Esc}[38;2;184;153;254m⠛${script:Esc}[38;2;248;249;252m⠿${script:Esc}[38;2;240;152;75m⢛${script:Esc}[38;2;150;200;100m⡛${script:Esc}[38;2;65;175;188m⠛${script:Esc}[38;2;58;136;255m⠿⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀${script:Esc}[38;2;77;103;238m⠋${script:Esc}[38;2;83;88;232m⠉${script:Esc}[38;2;110;116;130m⠂${script:Esc}[38;2;115;121;135m⠠${script:Esc}[38;2;116;122;136m⠄${script:Esc}[38;2;120;126;140m⡀⠀${script:Esc}[38;2;164;170;192m⠈⡩⠕⡠${script:Esc}[38;2;105;111;125m⠁⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;122;128;142m⠈⠀${script:Esc}[38;2;129;135;149m⠒${script:Esc}[38;2;164;170;192m⠐⣟⡽⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀"
  ),
  @(
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;246;178;146m⢸⣿⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;126;132;146m⠚${script:Esc}[38;2;236;154;121m⢸⣿${script:Esc}[38;2;128;134;148m⠱⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;124;130;144m⠊⠀${script:Esc}[38;2;224;128;94m⢸⣿${script:Esc}[38;2;98;104;118m⡅${script:Esc}[38;2;128;134;148m⠲⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;122;128;142m⠐${script:Esc}[38;2;123;129;143m⠃⠀⠀${script:Esc}[38;2;248;249;252m⢸⣿${script:Esc}[38;2;67;189;157m⣶⠀${script:Esc}[38;2;128;134;148m⢰⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀${script:Esc}[38;2;87;85;231m⣘${script:Esc}[38;2;95;89;234m⣠${script:Esc}[38;2;106;94;238m⣴${script:Esc}[38;2;117;99;242m⣶${script:Esc}[38;2;136;112;247m⠿${script:Esc}[38;2;160;132;250m⠛${script:Esc}[38;2;248;249;252m⠉${script:Esc}[38;2;130;201;107m⠟${script:Esc}[38;2;164;170;192m⣸${script:Esc}[38;2;97;103;117m⢤${script:Esc}[38;2;164;170;192m⡠${script:Esc}[38;2;128;134;148m⡀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀${script:Esc}[38;2;71;117;245m⢲${script:Esc}[38;2;73;113;243m⣿${script:Esc}[38;2;79;99;237m⡿${script:Esc}[38;2;87;85;231m⣟${script:Esc}[38;2;101;91;236m⡋${script:Esc}[38;2;117;99;242m⢁${script:Esc}[38;2;122;128;142m⡀⠀⠀⠀${script:Esc}[38;2;164;170;192m⠁⠜⢉⠦⣠⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀${script:Esc}[38;2;71;117;245m⠉⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;124;130;144m⠉⠀${script:Esc}[38;2;125;131;145m⠈⠁${script:Esc}[38;2;164;170;192m⠑⠲⠁⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀"
  ),
  @(
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;246;178;146m⢸⣿⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;129;135;149m⠠${script:Esc}[38;2;236;154;121m⢾⣿${script:Esc}[38;2;125;131;145m⠈${script:Esc}[38;2;124;130;144m⠂⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;129;135;149m⣦${script:Esc}[38;2;224;128;94m⢹⣿⠀${script:Esc}[38;2;122;128;142m⠈⠃${script:Esc}[38;2;120;126;140m⡀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;130;136;150m⣄${script:Esc}[38;2;65;175;188m⣦${script:Esc}[38;2;248;249;252m⣼⣿${script:Esc}[38;2;164;170;192m⢀⠀⠀${script:Esc}[38;2;119;125;139m⠘${script:Esc}[38;2;117;123;137m⢀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;131;137;151m⣤${script:Esc}[38;2;117;99;242m⣊${script:Esc}[38;2;126;104;245m⣽${script:Esc}[38;2;146;120;248m⡿${script:Esc}[38;2;248;249;252m⠃${script:Esc}[38;2;164;170;192m⠚⢢⠧⡰${script:Esc}[38;2;116;122;136m⡈${script:Esc}[38;2;164;170;192m⣅⣀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;79;99;237m⣠${script:Esc}[38;2;85;84;230m⣿${script:Esc}[38;2;93;88;233m⡿${script:Esc}[38;2;114;98;241m⠋⠀⠀${script:Esc}[38;2;121;127;141m⢀⣀⠀${script:Esc}[38;2;164;170;192m⡥⠘⢬⠏⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀${script:Esc}[38;2;71;117;245m⠻⣿${script:Esc}[38;2;79;99;237m⠏${script:Esc}[38;2;128;134;148m⠒⠀${script:Esc}[38;2;125;131;145m⠉${script:Esc}[38;2;124;130;144m⠁⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀"
  ),
  @(
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;246;178;146m⣸⣿${script:Esc}[38;2;122;128;142m⡀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;113;119;133m⡄${script:Esc}[38;2;236;154;121m⢹⣿${script:Esc}[38;2;121;127;141m⠈${script:Esc}[38;2;116;122;136m⢠${script:Esc}[38;2;115;121;135m⡀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;98;104;118m⢀${script:Esc}[38;2;105;111;125m⠊⠀${script:Esc}[38;2;224;128;94m⢸⣿⠀⠀${script:Esc}[38;2;111;117;131m⠐${script:Esc}[38;2;110;116;130m⡄⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;58;136;255m⣠${script:Esc}[38;2;64;168;203m⣁${script:Esc}[38;2;110;202;113m⣀${script:Esc}[38;2;239;187;73m⣀${script:Esc}[38;2;248;249;252m⣼⣿${script:Esc}[38;2;164;170;192m⢀⢀⠀${script:Esc}[38;2;164;170;192m⡀⡆⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;58;136;255m⢻${script:Esc}[38;2;64;168;203m⠛${script:Esc}[38;2;110;202;113m⠛${script:Esc}[38;2;239;187;73m⠛${script:Esc}[38;2;131;108;246m⣿${script:Esc}[38;2;248;249;252m⡏${script:Esc}[38;2;164;170;192m⠛⠺⠰⠃⡧⡽⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;107;113;127m⠑${script:Esc}[38;2;117;123;137m⡄${script:Esc}[38;2;95;89;234m⢰⣿${script:Esc}[38;2;109;95;239m⠇⠀⠀${script:Esc}[38;2;116;122;136m⡤${script:Esc}[38;2;108;114;128m⠘${script:Esc}[38;2;106;112;126m⠁${script:Esc}[38;2;164;170;192m⠁⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;71;117;245m⢘${script:Esc}[38;2;73;113;243m⣿${script:Esc}[38;2;74;110;242m⣿${script:Esc}[38;2;131;137;151m⠔${script:Esc}[38;2;124;130;144m⠈${script:Esc}[38;2;121;127;141m⠁⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;71;117;245m⠉⠉⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m"
  )
)
# END LOGO FRAMES

function Show-LogoFrame {
  param(
    [int]$Index,
    [string]$Line3,
    [string]$Line4,
    [string]$Line5
  )
  $frame = $script:LogoFrames[$Index]
  $e = $script:Esc
  for ($r = 0; $r -lt $frame.Count; $r++) {
    $suffix = ""
    if ($r -eq 3) { $suffix = "  $Line3" }
    elseif ($r -eq 4) { $suffix = "  $Line4" }
    elseif ($r -eq 5) { $suffix = "  $Line5" }
    [Console]::Write("$($frame[$r])$suffix${e}[K`n")
  }
}

function Resolve-BaseUrl {
  if ($env:TETHER_RELEASE_BASE) {
    $base = $env:TETHER_RELEASE_BASE.TrimEnd("/")
    $tag = if ($Version) { if ($Version.StartsWith("v")) { $Version } else { "v$Version" } } else { "local" }
    return @{ Base = $base; Tag = $tag }
  }
  if ($Version) {
    $tag = if ($Version.StartsWith("v")) { $Version } else { "v$Version" }
    return @{ Base = "https://github.com/$Repo/releases/download/$tag"; Tag = $tag }
  }
  $req = [Net.HttpWebRequest]::Create("https://github.com/$Repo/releases/latest")
  $req.AllowAutoRedirect = $true
  $req.UserAgent = "Tether-Setup"
  $resp = $req.GetResponse()
  try {
    $finalUri = $resp.ResponseUri.AbsoluteUri
  } finally {
    $resp.Close()
  }
  if ($finalUri -match "/releases/tag/([^/]+)$") {
    $tag = $Matches[1]
    return @{ Base = "https://github.com/$Repo/releases/download/$tag"; Tag = $tag }
  }
  return @{ Base = "https://github.com/$Repo/releases/latest/download"; Tag = "latest" }
}

$Resolved = Resolve-BaseUrl
$BaseUrl = $Resolved.Base
$DisplayVer = $Resolved.Tag
$Asset = "tether-node_windows_$Arch.exe"

$TmpDir = Join-Path ([IO.Path]::GetTempPath()) ("tether-setup-" + [Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $TmpDir -Force | Out-Null

try {
  $SumsPath = Join-Path $TmpDir "SHA256SUMS"
  $AssetPath = Join-Path $TmpDir $Asset

  # Fetch SHA256SUMS.
  $wcSums = New-Object Net.WebClient
  try {
    $wcSums.DownloadFile("$BaseUrl/SHA256SUMS", $SumsPath)
  } finally {
    $wcSums.Dispose()
  }

  # Look up expected checksum.
  $ExpectedSha = $null
  foreach ($line in (Get-Content -Path $SumsPath)) {
    if ($line -match '^\s*([0-9a-fA-F]{64})\s+\*?(\./)?(.+?)\s*$') {
      if ($Matches[3] -eq $Asset) {
        $ExpectedSha = $Matches[1].ToLowerInvariant()
        break
      }
    }
  }
  if (-not $ExpectedSha) {
    throw "No checksum for $Asset in SHA256SUMS"
  }

  # Download binary with animated logo when interactive.
  if ($UseAnim) {
    $e = $script:Esc
    $titleLine = "${e}[1mTether Windows node setup${e}[0m ${e}[2m$DisplayVer${e}[0m"
    $metaLine  = "${e}[2mwindows/$Arch · reverse node${e}[0m"
    $spinLine  = "${e}[38;2;227;143;115m↻${e}[0m ${e}[2mDownloading $Asset…${e}[0m"

    $wc = New-Object Net.WebClient
    $cursorHidden = $false
    try {
      [Console]::Write("${e}[?25l")
      $cursorHidden = $true
      $task = $wc.DownloadFileTaskAsync([Uri]"$BaseUrl/$Asset", $AssetPath)
      $idx = 0
      $first = $true
      while (-not $task.IsCompleted) {
        if (-not $first) { [Console]::Write("${e}[9A") }
        Show-LogoFrame -Index $idx -Line3 $titleLine -Line4 $metaLine -Line5 $spinLine
        $first = $false
        $idx = ($idx + 1) % $script:LogoFrames.Count
        Start-Sleep -Milliseconds 100
      }
      if (-not $first) { [Console]::Write("${e}[9A") }
      if ($task.IsFaulted) {
        $failLine = "${e}[31m✗${e}[0m Download failed: $Asset"
        Show-LogoFrame -Index 0 -Line3 $titleLine -Line4 $metaLine -Line5 $failLine
        throw $task.Exception.InnerException
      }
      $doneLine = "${e}[32m✓${e}[0m ${e}[2mDownloaded $Asset${e}[0m"
      Show-LogoFrame -Index 0 -Line3 $titleLine -Line4 $metaLine -Line5 $doneLine
    } finally {
      if ($cursorHidden) { [Console]::Write("${e}[?25h") }
      $wc.Dispose()
    }
  } else {
    Write-Output "[setup] version=$DisplayVer platform=windows/$Arch role=node"
    Write-Output "[setup] downloading $Asset"
    $wc = New-Object Net.WebClient
    try {
      $wc.DownloadFile("$BaseUrl/$Asset", $AssetPath)
    } finally {
      $wc.Dispose()
    }
  }

  # Verify SHA256.
  $ActualSha = (Get-FileHash -Path $AssetPath -Algorithm SHA256).Hash.ToLowerInvariant()
  if ($ActualSha -ne $ExpectedSha) {
    Remove-Item -Force -ErrorAction SilentlyContinue $AssetPath
    throw "SHA256SUMS mismatch for ${Asset}: expected $ExpectedSha, got $ActualSha"
  }
  if ($UseAnim) {
    $e = $script:Esc
    [Console]::Write("${e}[32m✓${e}[0m  SHA256SUMS verified ${e}[2m($Asset)${e}[0m`n")
  } else {
    Write-Output "[setup] sha256 ok: $Asset ($ActualSha)"
  }

  # Install into %LOCALAPPDATA%\Tether\bin\tether-node.exe.
  $BinDir = Join-Path $env:LOCALAPPDATA "Tether\bin"
  New-Item -ItemType Directory -Path $BinDir -Force | Out-Null
  $Target = Join-Path $BinDir "tether-node.exe"
  $OldTarget = Join-Path $BinDir "tether-node.exe.old"
  if (Test-Path $OldTarget) {
    Remove-Item -Force -ErrorAction SilentlyContinue $OldTarget
  }
  if (Test-Path $Target) {
    Move-Item -Force -Path $Target -Destination $OldTarget
  }
  Move-Item -Force -Path $AssetPath -Destination $Target
  Remove-Item -Force -ErrorAction SilentlyContinue $OldTarget

  # Add to user PATH if missing.
  $UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
  $PathEntries = if ($UserPath) { $UserPath -split ";" | Where-Object { $_ -ne "" } } else { @() }
  if (-not ($PathEntries | Where-Object { $_.TrimEnd("\") -ieq $BinDir.TrimEnd("\") })) {
    $NewUserPath = if ($UserPath) { "$UserPath;$BinDir" } else { $BinDir }
    [Environment]::SetEnvironmentVariable("Path", $NewUserPath, "User")
    $env:PATH = "$BinDir;$env:PATH"
  }

  if ($UseAnim) {
    $e = $script:Esc
    [Console]::Write("${e}[32m✓${e}[0m  Installed to $Target`n")
  } else {
    Write-Output "[setup] installed $Target"
  }
} finally {
  Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $TmpDir
}

# Hand off to tether-node setup.
$SetupArgs = @("setup")
if ($Hub) {
  $SetupArgs += @("--hub", $Hub)
}
if ($Yes) {
  $SetupArgs += "--yes"
}
& $Target @SetupArgs

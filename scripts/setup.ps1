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
    "⠀⠀⠀${script:Esc}[38;2;41;196;177m⣀${script:Esc}[38;2;40;195;176m⣤⣤⣤⣤⣤⣤⣤⣤⣤⣤⣤⣤${script:Esc}[38;2;41;196;177m⣀⠀⠀⠀${script:Esc}[0m",
    "⠀${script:Esc}[38;2;42;200;180m⢠${script:Esc}[38;2;42;199;180m⣾${script:Esc}[38;2;41;198;179m⣿${script:Esc}[38;2;41;197;177m⡿${script:Esc}[38;2;40;195;176m⠿⠿⠿⠿⠿⠿⠿${script:Esc}[38;2;41;196;177m⡟${script:Esc}[38;2;40;195;176m⠿⠿${script:Esc}[38;2;41;197;177m⢿${script:Esc}[38;2;41;198;179m⣿${script:Esc}[38;2;42;199;180m⣷${script:Esc}[38;2;42;200;180m⡄⠀${script:Esc}[0m",
    "⠀${script:Esc}[38;2;43;204;184m⣾⣿⡏⠀⠀⠀⠀⠀${script:Esc}[38;2;37;181;163m⠉${script:Esc}[38;2;46;212;191m⢻⣿⣷⠀⠀⠀${script:Esc}[38;2;43;204;184m⢹⣿⣷⠀${script:Esc}[0m",
    "⠀${script:Esc}[38;2;43;206;186m⠹${script:Esc}[38;2;44;208;187m⣿${script:Esc}[38;2;44;209;188m⣿${script:Esc}[38;2;44;210;189m⣦${script:Esc}[38;2;45;210;189m⣤⣤⣤⡤${script:Esc}[38;2;65;217;198m⢀${script:Esc}[38;2;63;217;197m⣾${script:Esc}[38;2;60;216;196m⣿${script:Esc}[38;2;57;215;195m⡟${script:Esc}[38;2;45;210;189m⣠⣤${script:Esc}[38;2;44;210;189m⣴${script:Esc}[38;2;44;209;188m⣿${script:Esc}[38;2;44;208;187m⣿${script:Esc}[38;2;43;206;186m⠏⠀${script:Esc}[0m",
    "⠀⠀${script:Esc}[38;2;44;208;188m⠈${script:Esc}[38;2;44;210;189m⠛⠿${script:Esc}[38;2;45;210;189m⠿⠿${script:Esc}[38;2;76;220;202m⢋${script:Esc}[38;2;76;220;201m⣤${script:Esc}[38;2;74;220;201m⣾${script:Esc}[38;2;71;219;200m⣿${script:Esc}[38;2;68;218;199m⡿${script:Esc}[38;2;45;210;189m⠿⠿⠿${script:Esc}[38;2;44;210;189m⠿⠛${script:Esc}[38;2;44;208;188m⠁⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;76;220;202m⢠${script:Esc}[38;2;77;220;202m⣾⣿⡟${script:Esc}[38;2;74;219;201m⠋${script:Esc}[38;2;42;200;180m⢰⣶⣶⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;75;220;201m⣾${script:Esc}[38;2;76;220;201m⣿${script:Esc}[38;2;76;220;202m⡏⠀⠀${script:Esc}[38;2;44;210;189m⢸⣿${script:Esc}[38;2;44;209;189m⣿⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;73;219;200m⠹⣿${script:Esc}[38;2;72;219;200m⣿${script:Esc}[38;2;68;218;199m⣤${script:Esc}[38;2;66;217;198m⣤${script:Esc}[38;2;63;217;197m⣾${script:Esc}[38;2;58;215;195m⣿${script:Esc}[38;2;55;215;194m⡿⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;69;218;199m⠙${script:Esc}[38;2;68;218;199m⠻${script:Esc}[38;2;67;218;198m⠿${script:Esc}[38;2;66;217;198m⠿${script:Esc}[38;2;65;217;198m⠿${script:Esc}[38;2;61;216;197m⠋⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m"
  ),
  @(
    "⠀⠀${script:Esc}[38;2;87;223;205m⣠${script:Esc}[38;2;84;222;204m⣶${script:Esc}[38;2;77;220;202m⣿${script:Esc}[38;2;66;218;198m⣿${script:Esc}[38;2;59;216;196m⣿${script:Esc}[38;2;50;213;193m⣶${script:Esc}[38;2;44;209;189m⣶${script:Esc}[38;2;42;202;182m⣦${script:Esc}[38;2;40;194;175m⣤${script:Esc}[38;2;38;186;168m⣤${script:Esc}[38;2;36;178;160m⣀${script:Esc}[38;2;33;170;153m⣀${script:Esc}[38;2;31;162;147m⡀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀${script:Esc}[38;2;95;225;208m⢰⣿${script:Esc}[38;2;94;225;208m⣿${script:Esc}[38;2;83;222;204m⠋${script:Esc}[38;2;67;218;199m⠉${script:Esc}[38;2;56;215;195m⠉${script:Esc}[38;2;48;213;192m⠛${script:Esc}[38;2;44;207;187m⠛${script:Esc}[38;2;42;200;180m⠻${script:Esc}[38;2;40;193;174m⠿${script:Esc}[38;2;38;188;169m⣏${script:Esc}[38;2;35;177;160m⠻${script:Esc}[38;2;33;169;152m⣿${script:Esc}[38;2;31;162;146m⣿${script:Esc}[38;2;30;156;141m⣶${script:Esc}[38;2;28;151;137m⡀⠀⠀⠀${script:Esc}[0m",
    "⠀${script:Esc}[38;2;97;226;208m⢸⣿⣿${script:Esc}[38;2;95;225;208m⡀⠀⠀⠀${script:Esc}[38;2;37;182;164m⠈${script:Esc}[38;2;37;184;166m⠙${script:Esc}[38;2;41;196;177m⢿${script:Esc}[38;2;42;200;180m⣿${script:Esc}[38;2;42;200;181m⣧⠀${script:Esc}[38;2;29;155;140m⢹${script:Esc}[38;2;28;152;137m⣿${script:Esc}[38;2;28;151;136m⣿⠀⠀⠀${script:Esc}[0m",
    "⠀⠀${script:Esc}[38;2;96;225;208m⠻${script:Esc}[38;2;95;225;208m⣿${script:Esc}[38;2;93;225;207m⣿${script:Esc}[38;2;86;223;205m⣶${script:Esc}[38;2;76;220;202m⣶${script:Esc}[38;2;68;218;199m⣦${script:Esc}[38;2;59;216;196m⣤${script:Esc}[38;2;51;213;193m⡤${script:Esc}[38;2;49;213;192m⢸${script:Esc}[38;2;48;213;192m⣿${script:Esc}[38;2;45;212;191m⣿${script:Esc}[38;2;36;180;163m⢀${script:Esc}[38;2;34;173;156m⣰${script:Esc}[38;2;31;162;146m⣿${script:Esc}[38;2;30;158;143m⣿⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀${script:Esc}[38;2;89;224;206m⠈${script:Esc}[38;2;88;223;205m⠙${script:Esc}[38;2;82;222;204m⠛${script:Esc}[38;2;75;220;201m⠛${script:Esc}[38;2;67;218;198m⠻${script:Esc}[38;2;83;222;204m⢋${script:Esc}[38;2;81;221;203m⣴${script:Esc}[38;2;75;220;201m⣿${script:Esc}[38;2;59;216;196m⠿${script:Esc}[38;2;54;214;194m⣷${script:Esc}[38;2;37;184;166m⣾${script:Esc}[38;2;35;177;160m⣿${script:Esc}[38;2;33;169;153m⠿${script:Esc}[38;2;32;163;148m⠃⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;91;224;206m⢠${script:Esc}[38;2;90;224;206m⣾${script:Esc}[38;2;89;224;206m⣿${script:Esc}[38;2;87;223;205m⣿${script:Esc}[38;2;37;183;165m⣶${script:Esc}[38;2;37;184;166m⣶⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;91;224;207m⣿⣿⡏${script:Esc}[38;2;39;192;173m⢸${script:Esc}[38;2;40;192;173m⣿${script:Esc}[38;2;40;193;174m⣿⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;90;224;206m⢿⣿${script:Esc}[38;2;89;224;206m⣧${script:Esc}[38;2;63;217;197m⣼${script:Esc}[38;2;48;213;192m⣿${script:Esc}[38;2;44;208;187m⣿⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;81;222;203m⠈${script:Esc}[38;2;79;221;203m⠻${script:Esc}[38;2;73;219;201m⠿${script:Esc}[38;2;64;217;198m⠿${script:Esc}[38;2;57;215;195m⠟${script:Esc}[38;2;48;213;192m⠃⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m"
  ),
  @(
    "⠀⠀⠀⠀${script:Esc}[38;2;136;236;222m⢰${script:Esc}[38;2;135;236;221m⣿${script:Esc}[38;2;132;235;221m⣿${script:Esc}[38;2;94;225;208m⣿${script:Esc}[38;2;78;221;202m⣿${script:Esc}[38;2;60;216;196m⣷${script:Esc}[38;2;41;199;180m⣤${script:Esc}[38;2;35;177;159m⣀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀${script:Esc}[38;2;141;237;223m⣿⣿⡇${script:Esc}[38;2;40;193;174m⠠${script:Esc}[38;2;56;215;195m⣙${script:Esc}[38;2;43;205;185m⢻${script:Esc}[38;2;39;189;170m⣧${script:Esc}[38;2;34;171;154m⠙${script:Esc}[38;2;28;152;137m⢷${script:Esc}[38;2;22;130;118m⣄⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀${script:Esc}[38;2;141;237;223m⢹⣿${script:Esc}[38;2;140;237;223m⣷${script:Esc}[38;2;128;234;219m⡀${script:Esc}[38;2;37;185;167m⠈${script:Esc}[38;2;37;184;166m⢻${script:Esc}[38;2;38;187;168m⣿${script:Esc}[38;2;39;189;170m⣷⡌${script:Esc}[38;2;20;122;111m⢿${script:Esc}[38;2;18;115;104m⡄⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;133;235;221m⠻${script:Esc}[38;2;130;234;220m⣿${script:Esc}[38;2;123;232;217m⣿${script:Esc}[38;2;94;225;208m⣶${script:Esc}[38;2;73;219;200m⣦${script:Esc}[38;2;46;212;191m⣌${script:Esc}[38;2;42;201;181m⣽⡇${script:Esc}[38;2;20;120;109m⢸${script:Esc}[38;2;19;119;108m⡇⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;110;229;213m⠈${script:Esc}[38;2;104;227;211m⠙${script:Esc}[38;2;83;222;204m⠛${script:Esc}[38;2;61;216;196m⠿${script:Esc}[38;2;69;218;199m⢿${script:Esc}[38;2;65;217;198m⣿${script:Esc}[38;2;59;216;196m⡇${script:Esc}[38;2;24;135;122m⠸${script:Esc}[38;2;21;123;112m⠁⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;96;225;208m⣷${script:Esc}[38;2;93;224;207m⣾${script:Esc}[38;2;90;224;206m⡿${script:Esc}[38;2;66;217;198m⠁⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;100;226;210m⢸${script:Esc}[38;2;100;226;209m⣿${script:Esc}[38;2;37;184;166m⣿⡇⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;98;226;209m⣿${script:Esc}[38;2;99;226;209m⣿${script:Esc}[38;2;44;207;186m⣿${script:Esc}[38;2;42;202;182m⣿⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;84;222;204m⠘${script:Esc}[38;2;82;222;203m⠿${script:Esc}[38;2;63;217;197m⠿${script:Esc}[38;2;48;213;192m⠋⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m"
  ),
  @(
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;47;212;192m⣴${script:Esc}[38;2;45;212;191m⣀${script:Esc}[38;2;135;236;221m⡿⣿⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;44;208;188m⠹${script:Esc}[38;2;43;206;185m⣿${script:Esc}[38;2;42;202;182m⣿${script:Esc}[38;2;39;188;170m⡌⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;38;188;170m⠹${script:Esc}[38;2;38;185;167m⣿${script:Esc}[38;2;37;183;165m⣿${script:Esc}[38;2;37;182;164m⡄⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;39;188;170m⢸${script:Esc}[38;2;39;190;172m⣿${script:Esc}[38;2;40;192;173m⣿⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;35;175;158m⢰⣿⡆${script:Esc}[38;2;46;212;191m⢿${script:Esc}[38;2;52;214;193m⣿${script:Esc}[38;2;56;215;195m⣇⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;36;180;162m⢸${script:Esc}[38;2;36;180;163m⣿${script:Esc}[38;2;36;181;163m⣿${script:Esc}[38;2;89;223;206m⢸${script:Esc}[38;2;88;223;205m⣿${script:Esc}[38;2;85;223;205m⣿⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;38;185;167m⢸⣿${script:Esc}[38;2;38;186;168m⣿${script:Esc}[38;2;98;226;209m⣿${script:Esc}[38;2;97;226;209m⣿⡇⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;41;198;178m⢿${script:Esc}[38;2;42;203;183m⣿${script:Esc}[38;2;98;226;209m⣿⡿⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;43;204;184m⠈${script:Esc}[38;2;63;217;197m⠿${script:Esc}[38;2;83;222;204m⠿${script:Esc}[38;2;87;223;205m⠁⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m"
  ),
  @(
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;57;215;195m⣶${script:Esc}[38;2;58;216;196m⣷${script:Esc}[38;2;60;216;196m⡎${script:Esc}[38;2;78;221;202m⢿${script:Esc}[38;2;94;225;208m⣿${script:Esc}[38;2;132;235;221m⣿${script:Esc}[38;2;135;236;221m⣿${script:Esc}[38;2;136;236;222m⡆⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;22;130;118m⣠${script:Esc}[38;2;44;208;188m⢸${script:Esc}[38;2;44;210;189m⣿${script:Esc}[38;2;48;213;192m⣿⠀${script:Esc}[38;2;56;215;195m⠋⠀${script:Esc}[38;2;141;237;223m⢸⣿⣿⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;18;115;104m⢠${script:Esc}[38;2;20;122;111m⣿${script:Esc}[38;2;39;192;173m⡈${script:Esc}[38;2;39;191;172m⣿${script:Esc}[38;2;39;189;171m⣿${script:Esc}[38;2;38;187;169m⣇⠀${script:Esc}[38;2;128;234;219m⢀${script:Esc}[38;2;140;237;223m⣾${script:Esc}[38;2;141;237;223m⣿⡏⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;19;119;108m⢸${script:Esc}[38;2;19;117;106m⠿${script:Esc}[38;2;18;114;104m⠃${script:Esc}[38;2;38;188;169m⢈${script:Esc}[38;2;46;212;191m⣡${script:Esc}[38;2;73;219;200m⣴${script:Esc}[38;2;94;225;208m⣶${script:Esc}[38;2;123;232;217m⣿${script:Esc}[38;2;130;234;220m⣿${script:Esc}[38;2;133;235;221m⠟⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;39;191;172m⣾⣿⡆${script:Esc}[38;2;43;205;185m⠻${script:Esc}[38;2;61;216;196m⠿${script:Esc}[38;2;83;222;204m⠛${script:Esc}[38;2;104;227;211m⣋${script:Esc}[38;2;110;229;213m⠁⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;40;195;175m⣿${script:Esc}[38;2;40;195;176m⣿⡇⠀${script:Esc}[38;2;44;209;189m⠘${script:Esc}[38;2;69;218;199m⣿${script:Esc}[38;2;70;219;200m⣿${script:Esc}[38;2;71;219;200m⡆⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;41;197;178m⢸⣿${script:Esc}[38;2;41;198;178m⣷⠀⠀${script:Esc}[38;2;86;223;205m⣿${script:Esc}[38;2;85;222;204m⣿${script:Esc}[38;2;84;222;204m⡇⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;41;198;178m⠈${script:Esc}[38;2;43;203;183m⢿${script:Esc}[38;2;44;208;187m⣿${script:Esc}[38;2;53;214;194m⣦${script:Esc}[38;2;87;223;205m⣼⣿⡿${script:Esc}[38;2;86;223;205m⠁⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;43;206;185m⠈${script:Esc}[38;2;50;213;193m⠻${script:Esc}[38;2;63;217;197m⠿${script:Esc}[38;2;78;221;202m⠿${script:Esc}[38;2;83;222;204m⠛⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m"
  ),
  @(
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;31;162;147m⢀${script:Esc}[38;2;33;170;153m⣀${script:Esc}[38;2;34;174;157m⡀${script:Esc}[38;2;50;213;193m⢠${script:Esc}[38;2;57;215;195m⣶${script:Esc}[38;2;59;216;196m⣿${script:Esc}[38;2;58;215;195m⡆${script:Esc}[38;2;50;213;193m⢰${script:Esc}[38;2;59;216;196m⣿${script:Esc}[38;2;66;218;198m⣿${script:Esc}[38;2;77;220;202m⣿${script:Esc}[38;2;84;222;204m⣶${script:Esc}[38;2;87;223;205m⣄⠀⠀${script:Esc}[0m",
    "⠀⠀⠀${script:Esc}[38;2;28;151;137m⢀${script:Esc}[38;2;30;156;141m⣶${script:Esc}[38;2;31;162;146m⣿${script:Esc}[38;2;33;169;152m⡿${script:Esc}[38;2;42;202;182m⢠${script:Esc}[38;2;45;211;190m⣿${script:Esc}[38;2;49;213;192m⣿${script:Esc}[38;2;56;215;195m⠏${script:Esc}[38;2;59;216;196m⠁${script:Esc}[38;2;48;213;192m⠚${script:Esc}[38;2;56;215;195m⠉${script:Esc}[38;2;67;218;199m⠉${script:Esc}[38;2;83;222;204m⠙${script:Esc}[38;2;94;225;208m⣿${script:Esc}[38;2;95;225;208m⣿⡆⠀${script:Esc}[0m",
    "⠀⠀⠀${script:Esc}[38;2;28;151;136m⣿${script:Esc}[38;2;28;152;137m⣿${script:Esc}[38;2;29;155;140m⡏⠀${script:Esc}[38;2;41;196;176m⢸${script:Esc}[38;2;41;196;177m⣿${script:Esc}[38;2;41;197;178m⣿⠀⠀⠀⠀⠀${script:Esc}[38;2;95;225;208m⢀${script:Esc}[38;2;97;226;208m⣿⣿⡇⠀${script:Esc}[0m",
    "⠀⠀⠀${script:Esc}[38;2;30;158;143m⣿${script:Esc}[38;2;31;162;146m⣿${script:Esc}[38;2;31;160;145m⠆${script:Esc}[38;2;45;212;191m⢀${script:Esc}[38;2;40;193;174m⢈${script:Esc}[38;2;42;202;182m⣩${script:Esc}[38;2;44;209;189m⣭${script:Esc}[38;2;51;213;193m⣤${script:Esc}[38;2;59;216;196m⣤${script:Esc}[38;2;68;218;199m⣴${script:Esc}[38;2;76;220;202m⣶${script:Esc}[38;2;86;223;205m⣶${script:Esc}[38;2;93;225;207m⣿${script:Esc}[38;2;95;225;208m⣿${script:Esc}[38;2;96;225;208m⠟⠀⠀${script:Esc}[0m",
    "⠀⠀⠀${script:Esc}[38;2;32;163;148m⠘${script:Esc}[38;2;33;167;151m⠏${script:Esc}[38;2;46;212;191m⢸⣿⣷${script:Esc}[38;2;42;201;181m⠻${script:Esc}[38;2;44;208;188m⠿${script:Esc}[38;2;50;213;193m⠿${script:Esc}[38;2;58;216;196m⠿${script:Esc}[38;2;67;218;198m⠟${script:Esc}[38;2;75;220;201m⠛${script:Esc}[38;2;82;222;204m⠛${script:Esc}[38;2;88;223;205m⠋${script:Esc}[38;2;89;224;206m⠁⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;49;213;192m⢸⣿⣿⠀⠀${script:Esc}[38;2;42;202;182m⠲${script:Esc}[38;2;45;211;190m⣿${script:Esc}[38;2;49;213;192m⣿${script:Esc}[38;2;52;214;193m⣆⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;50;213;193m⢸⣿⣿⠀⠀⠀${script:Esc}[38;2;66;218;198m⢸${script:Esc}[38;2;66;217;198m⣿${script:Esc}[38;2;64;217;198m⣿⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;50;213;193m⢿${script:Esc}[38;2;52;214;193m⣿${script:Esc}[38;2;55;215;194m⣷${script:Esc}[38;2;63;217;197m⣤${script:Esc}[38;2;72;219;200m⣤⣿⣿${script:Esc}[38;2;70;219;200m⠏⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;54;214;194m⠙${script:Esc}[38;2;59;216;196m⠿${script:Esc}[38;2;64;217;198m⠿${script:Esc}[38;2;70;219;200m⠿${script:Esc}[38;2;72;219;200m⠟${script:Esc}[38;2;73;219;200m⠉⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m"
  ),
  @(
    "⠀⠀⠀${script:Esc}[38;2;41;196;177m⣀${script:Esc}[38;2;40;195;176m⣤⣤⣤⣤⠀${script:Esc}[38;2;49;213;192m⣠${script:Esc}[38;2;50;213;193m⣴⣶⡆${script:Esc}[38;2;40;195;176m⢠⣤⣤${script:Esc}[38;2;41;196;177m⣀⠀⠀⠀${script:Esc}[0m",
    "⠀${script:Esc}[38;2;42;200;180m⢠${script:Esc}[38;2;42;199;180m⣾${script:Esc}[38;2;41;198;179m⣿${script:Esc}[38;2;41;197;177m⡿${script:Esc}[38;2;40;195;176m⠿⠿${script:Esc}[38;2;43;205;184m⢁${script:Esc}[38;2;45;212;191m⣾${script:Esc}[38;2;47;213;192m⣿${script:Esc}[38;2;50;213;193m⡿⠛⠡${script:Esc}[38;2;40;195;176m⠾⠿${script:Esc}[38;2;41;197;177m⢿${script:Esc}[38;2;41;198;179m⣿${script:Esc}[38;2;42;199;180m⣷${script:Esc}[38;2;42;200;180m⡄⠀${script:Esc}[0m",
    "⠀${script:Esc}[38;2;43;204;184m⣾⣿⡏⠀⠀⠀${script:Esc}[38;2;42;203;183m⣼${script:Esc}[38;2;43;204;184m⣿${script:Esc}[38;2;44;207;186m⡟⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;43;204;184m⢹⣿⣷⠀${script:Esc}[0m",
    "⠀${script:Esc}[38;2;43;206;186m⠹${script:Esc}[38;2;44;208;187m⣿${script:Esc}[38;2;44;209;188m⣿${script:Esc}[38;2;44;210;189m⣦${script:Esc}[38;2;45;210;189m⠄${script:Esc}[38;2;71;219;200m⣀⣤${script:Esc}[38;2;45;210;189m⣤⣤⣤⣤⣤⣤⣤${script:Esc}[38;2;44;210;189m⣴${script:Esc}[38;2;44;209;188m⣿${script:Esc}[38;2;44;208;187m⣿${script:Esc}[38;2;43;206;186m⠏⠀${script:Esc}[0m",
    "⠀⠀${script:Esc}[38;2;44;208;188m⠈${script:Esc}[38;2;44;210;189m⠛⠿⠀${script:Esc}[38;2;73;219;200m⣿⣿${script:Esc}[38;2;45;210;189m⠿⠿⠿⠿⠿⠿⠿${script:Esc}[38;2;44;210;189m⠿⠛${script:Esc}[38;2;44;208;188m⠁⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;75;220;201m⢀⣿⣿⠀${script:Esc}[38;2;40;194;175m⠲${script:Esc}[38;2;40;196;176m⣶${script:Esc}[38;2;41;198;179m⣶${script:Esc}[38;2;42;200;181m⣦${script:Esc}[38;2;42;201;181m⡀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;75;220;201m⠸⣿⣿⠀⠀${script:Esc}[38;2;41;197;178m⠈${script:Esc}[38;2;45;211;190m⣿${script:Esc}[38;2;45;210;190m⣿${script:Esc}[38;2;44;210;189m⡇⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;74;220;201m⢿${script:Esc}[38;2;73;219;201m⣿${script:Esc}[38;2;72;219;200m⣧${script:Esc}[38;2;67;218;198m⣤${script:Esc}[38;2;65;217;198m⣤${script:Esc}[38;2;61;216;196m⣿${script:Esc}[38;2;57;215;195m⣿${script:Esc}[38;2;52;214;193m⠇⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;69;218;199m⠙${script:Esc}[38;2;68;218;199m⠿${script:Esc}[38;2;66;218;198m⠿${script:Esc}[38;2;66;217;198m⠿${script:Esc}[38;2;64;217;197m⠟${script:Esc}[38;2;61;216;196m⠋⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m"
  ),
  @(
    "⠀⠀${script:Esc}[38;2;87;223;205m⣠${script:Esc}[38;2;84;222;204m⣶${script:Esc}[38;2;77;220;202m⣿${script:Esc}[38;2;66;218;198m⣿${script:Esc}[38;2;59;216;196m⣿${script:Esc}[38;2;50;213;193m⣶${script:Esc}[38;2;44;209;189m⡶${script:Esc}[38;2;46;212;191m⢂${script:Esc}[38;2;45;212;191m⣠${script:Esc}[38;2;44;208;188m⣴${script:Esc}[38;2;43;204;184m⣦⠀${script:Esc}[38;2;31;162;147m⡀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀${script:Esc}[38;2;95;225;208m⢰⣿${script:Esc}[38;2;94;225;208m⣿${script:Esc}[38;2;83;222;204m⠋${script:Esc}[38;2;67;218;199m⠉${script:Esc}[38;2;56;215;195m⠉${script:Esc}[38;2;48;213;192m⢋${script:Esc}[38;2;47;212;192m⣴⣿⣿${script:Esc}[38;2;45;211;190m⠿${script:Esc}[38;2;43;204;184m⠛${script:Esc}[38;2;32;166;150m⣠${script:Esc}[38;2;31;162;146m⣿${script:Esc}[38;2;30;156;141m⣶${script:Esc}[38;2;28;151;137m⡀⠀⠀⠀${script:Esc}[0m",
    "⠀${script:Esc}[38;2;97;226;208m⢸⣿⣿${script:Esc}[38;2;95;225;208m⡀⠀⠀${script:Esc}[38;2;45;211;190m⣾${script:Esc}[38;2;45;212;191m⣿${script:Esc}[38;2;46;212;191m⡟${script:Esc}[38;2;47;212;192m⠁⠀⠀⠀${script:Esc}[38;2;29;155;140m⢹${script:Esc}[38;2;28;152;137m⣿${script:Esc}[38;2;28;151;136m⣿⠀⠀⠀${script:Esc}[0m",
    "⠀⠀${script:Esc}[38;2;96;225;208m⠻${script:Esc}[38;2;95;225;208m⣿${script:Esc}[38;2;93;225;207m⣿${script:Esc}[38;2;86;223;205m⣶${script:Esc}[38;2;76;220;202m⠶${script:Esc}[38;2;88;223;206m⣦⣤${script:Esc}[38;2;51;213;193m⣤${script:Esc}[38;2;44;209;189m⣤${script:Esc}[38;2;42;202;182m⣄${script:Esc}[38;2;40;193;174m⣀${script:Esc}[38;2;38;185;167m⣀${script:Esc}[38;2;34;173;156m⣰${script:Esc}[38;2;31;162;146m⣿${script:Esc}[38;2;30;158;143m⣿⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀${script:Esc}[38;2;89;224;206m⠈${script:Esc}[38;2;88;223;205m⠙${script:Esc}[38;2;82;222;204m⠛⠀${script:Esc}[38;2;92;224;207m⣿⡿${script:Esc}[38;2;50;213;193m⠿${script:Esc}[38;2;44;208;188m⠿${script:Esc}[38;2;42;201;181m⠿${script:Esc}[38;2;40;193;174m⣿${script:Esc}[38;2;38;185;167m⣿${script:Esc}[38;2;35;177;160m⣿${script:Esc}[38;2;33;169;153m⠿${script:Esc}[38;2;32;163;148m⠃⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;95;225;208m⣿⣿${script:Esc}[38;2;40;193;174m⢶${script:Esc}[38;2;39;190;172m⣶${script:Esc}[38;2;39;189;170m⣦⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;95;225;208m⢸⣿⣿${script:Esc}[38;2;39;188;170m⠈${script:Esc}[38;2;40;195;176m⢿${script:Esc}[38;2;41;196;177m⣿${script:Esc}[38;2;41;197;177m⣇⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;94;225;207m⠘⣿${script:Esc}[38;2;93;225;207m⣿${script:Esc}[38;2;81;221;203m⣤${script:Esc}[38;2;60;216;196m⣼${script:Esc}[38;2;48;213;192m⣿${script:Esc}[38;2;44;210;189m⡿⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;85;223;205m⠙${script:Esc}[38;2;81;221;203m⠻${script:Esc}[38;2;73;219;201m⠿${script:Esc}[38;2;65;217;198m⠿${script:Esc}[38;2;58;215;195m⠟${script:Esc}[38;2;46;212;191m⠁⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m"
  ),
  @(
    "⠀⠀⠀⠀${script:Esc}[38;2;136;236;222m⢰${script:Esc}[38;2;135;236;221m⣿${script:Esc}[38;2;132;235;221m⣿${script:Esc}[38;2;94;225;208m⣿${script:Esc}[38;2;78;221;202m⣿${script:Esc}[38;2;60;216;196m⠗${script:Esc}[38;2;43;205;185m⢀${script:Esc}[38;2;42;200;180m⣠${script:Esc}[38;2;39;190;171m⣄⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀${script:Esc}[38;2;141;237;223m⣿⣿⡇⠀${script:Esc}[38;2;56;215;195m⣡${script:Esc}[38;2;52;214;193m⣾${script:Esc}[38;2;49;213;192m⣿${script:Esc}[38;2;45;210;190m⡿${script:Esc}[38;2;39;190;171m⠿${script:Esc}[38;2;21;124;112m⢀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀${script:Esc}[38;2;141;237;223m⢹⣿${script:Esc}[38;2;140;237;223m⣷${script:Esc}[38;2;128;234;219m⡀${script:Esc}[38;2;53;214;194m⠿⣿${script:Esc}[38;2;52;214;193m⠋${script:Esc}[38;2;21;124;112m⠐⣾${script:Esc}[38;2;20;122;111m⣿${script:Esc}[38;2;18;115;104m⡄⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;133;235;221m⠻${script:Esc}[38;2;130;234;220m⣿${script:Esc}[38;2;123;232;217m⣿${script:Esc}[38;2;94;225;208m⣶${script:Esc}[38;2;97;226;209m⣦⣄⠀${script:Esc}[38;2;20;122;111m⣿${script:Esc}[38;2;20;120;109m⣿${script:Esc}[38;2;19;119;108m⡇⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;110;229;213m⠈${script:Esc}[38;2;104;227;211m⢙${script:Esc}[38;2;83;222;204m⠛${script:Esc}[38;2;100;226;210m⢿⣿⠀${script:Esc}[38;2;29;154;140m⣿${script:Esc}[38;2;26;142;129m⡿${script:Esc}[38;2;21;123;112m⠁⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;42;202;182m⠈${script:Esc}[38;2;42;200;180m⣿${script:Esc}[38;2;104;227;211m⣿${script:Esc}[38;2;103;227;211m⣿⠀${script:Esc}[38;2;29;154;140m⠁⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;106;228;212m⣼⣿${script:Esc}[38;2;39;189;170m⣿${script:Esc}[38;2;39;190;171m⡆⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;104;228;211m⣿${script:Esc}[38;2;105;228;211m⣿${script:Esc}[38;2;44;210;189m⣿${script:Esc}[38;2;43;206;186m⣷⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;91;224;207m⠹${script:Esc}[38;2;85;222;204m⠿${script:Esc}[38;2;64;217;197m⠿${script:Esc}[38;2;53;214;194m⠃⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m"
  ),
  @(
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;154;241;228m⣿${script:Esc}[38;2;97;226;209m⣿⠀${script:Esc}[38;2;35;177;160m⡀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;157;241;229m⣿${script:Esc}[38;2;52;214;193m⣿${script:Esc}[38;2;44;210;189m⣶${script:Esc}[38;2;37;183;165m⠇⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;156;241;228m⣿${script:Esc}[38;2;62;216;197m⡿${script:Esc}[38;2;48;213;192m⠁⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;61;216;196m⢠⠀${script:Esc}[38;2;140;237;223m⣿${script:Esc}[38;2;89;223;206m⢃${script:Esc}[38;2;90;224;206m⣠${script:Esc}[38;2;88;223;206m⣀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;56;215;195m⣸${script:Esc}[38;2;58;215;195m⣿${script:Esc}[38;2;59;216;196m⡿${script:Esc}[38;2;94;225;208m⢸⣿${script:Esc}[38;2;94;225;207m⣿⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;43;206;186m⢿${script:Esc}[38;2;44;207;186m⣿${script:Esc}[38;2;44;207;187m⣇${script:Esc}[38;2;100;226;209m⣸${script:Esc}[38;2;99;226;209m⣿⡿⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;40;192;173m⠸${script:Esc}[38;2;39;192;173m⣿${script:Esc}[38;2;39;191;173m⣿${script:Esc}[38;2;104;228;211m⣿${script:Esc}[38;2;104;227;211m⣿⡇⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;43;203;183m⢿${script:Esc}[38;2;44;208;187m⣿${script:Esc}[38;2;104;227;211m⣿${script:Esc}[38;2;104;228;211m⡿⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;44;210;189m⠈${script:Esc}[38;2;69;218;199m⠿${script:Esc}[38;2;90;224;206m⠿${script:Esc}[38;2;93;225;207m⠁⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m"
  ),
  @(
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;35;177;159m⣀${script:Esc}[38;2;41;199;180m⣤${script:Esc}[38;2;60;216;196m⣾${script:Esc}[38;2;78;221;202m⣿${script:Esc}[38;2;94;225;208m⣿${script:Esc}[38;2;132;235;221m⣿${script:Esc}[38;2;135;236;221m⣿${script:Esc}[38;2;136;236;222m⡆⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;22;130;118m⣠${script:Esc}[38;2;28;152;137m⣾${script:Esc}[38;2;34;171;154m⡏${script:Esc}[38;2;53;214;194m⢻${script:Esc}[38;2;49;213;192m⣟${script:Esc}[38;2;56;215;195m⣋${script:Esc}[38;2;42;203;183m⡄${script:Esc}[38;2;141;237;223m⢸⣿⣿⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;18;115;104m⢠${script:Esc}[38;2;20;122;111m⣿${script:Esc}[38;2;22;127;115m⣿${script:Esc}[38;2;23;132;119m⠃${script:Esc}[38;2;65;217;198m⣾${script:Esc}[38;2;64;217;197m⣿${script:Esc}[38;2;59;216;196m⠟${script:Esc}[38;2;128;234;219m⢀${script:Esc}[38;2;140;237;223m⣾${script:Esc}[38;2;141;237;223m⣿⡏⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;19;119;108m⢸${script:Esc}[38;2;20;120;109m⣿${script:Esc}[38;2;20;121;110m⡏${script:Esc}[38;2;67;218;198m⣰⣿${script:Esc}[38;2;73;219;200m⣷${script:Esc}[38;2;94;225;208m⣶${script:Esc}[38;2;123;232;217m⣿${script:Esc}[38;2;130;234;220m⣿${script:Esc}[38;2;133;235;221m⠟⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;21;123;112m⠈${script:Esc}[38;2;24;135;122m⠏${script:Esc}[38;2;60;216;196m⣰${script:Esc}[38;2;64;217;198m⣿${script:Esc}[38;2;66;217;198m⣿${script:Esc}[38;2;66;218;198m⠃${script:Esc}[38;2;83;222;204m⢙${script:Esc}[38;2;104;227;211m⣋${script:Esc}[38;2;110;229;213m⣡⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;45;211;190m⢰${script:Esc}[38;2;50;213;193m⣿${script:Esc}[38;2;54;214;194m⣿${script:Esc}[38;2;56;215;195m⠃⠀${script:Esc}[38;2;83;222;204m⢸${script:Esc}[38;2;82;222;204m⣿⣿⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;43;204;184m⢸⣿⣿${script:Esc}[38;2;42;202;182m⡀⠀${script:Esc}[38;2;92;224;207m⣸${script:Esc}[38;2;90;224;206m⣿${script:Esc}[38;2;89;224;206m⣿⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;44;207;187m⢿${script:Esc}[38;2;45;211;190m⣿${script:Esc}[38;2;54;214;194m⣷${script:Esc}[38;2;90;224;206m⣴${script:Esc}[38;2;92;224;207m⣿⣿⠃⠀⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;51;214;193m⠙${script:Esc}[38;2;64;217;197m⠿${script:Esc}[38;2;81;221;203m⠿${script:Esc}[38;2;88;223;205m⠟${script:Esc}[38;2;90;224;206m⠁⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m"
  ),
  @(
    "⠀⠀⠀⠀⠀${script:Esc}[38;2;31;162;147m⢀${script:Esc}[38;2;33;170;153m⣀${script:Esc}[38;2;36;178;160m⣀${script:Esc}[38;2;38;186;168m⣤${script:Esc}[38;2;40;194;175m⣤${script:Esc}[38;2;42;202;182m⣴${script:Esc}[38;2;44;209;189m⣶${script:Esc}[38;2;50;213;193m⣶${script:Esc}[38;2;59;216;196m⣿${script:Esc}[38;2;66;218;198m⣿${script:Esc}[38;2;77;220;202m⣿${script:Esc}[38;2;84;222;204m⣶${script:Esc}[38;2;87;223;205m⣄⠀⠀${script:Esc}[0m",
    "⠀⠀⠀${script:Esc}[38;2;28;151;137m⢀${script:Esc}[38;2;30;156;141m⣶${script:Esc}[38;2;31;162;146m⣿${script:Esc}[38;2;33;169;152m⣿${script:Esc}[38;2;35;177;160m⣿${script:Esc}[38;2;38;185;167m⠿${script:Esc}[38;2;40;193;174m⠿${script:Esc}[38;2;42;200;180m⠟${script:Esc}[38;2;44;207;187m⠛${script:Esc}[38;2;48;213;192m⡛${script:Esc}[38;2;56;215;195m⠉${script:Esc}[38;2;67;218;199m⠉${script:Esc}[38;2;83;222;204m⠙${script:Esc}[38;2;94;225;208m⣿${script:Esc}[38;2;95;225;208m⣿⡆⠀${script:Esc}[0m",
    "⠀⠀⠀${script:Esc}[38;2;28;151;136m⣿${script:Esc}[38;2;28;152;137m⣿${script:Esc}[38;2;29;155;140m⡏⠀⠀⠀⠀${script:Esc}[38;2;59;216;196m⣿${script:Esc}[38;2;58;216;196m⣿${script:Esc}[38;2;58;215;195m⡇⠀⠀${script:Esc}[38;2;95;225;208m⢀${script:Esc}[38;2;97;226;208m⣿⣿⡇⠀${script:Esc}[0m",
    "⠀⠀⠀${script:Esc}[38;2;30;158;143m⣿${script:Esc}[38;2;31;162;146m⣿${script:Esc}[38;2;34;173;156m⣆${script:Esc}[38;2;38;185;167m⣀${script:Esc}[38;2;40;193;174m⣀⠀${script:Esc}[38;2;68;218;199m⣸${script:Esc}[38;2;67;218;198m⣿${script:Esc}[38;2;66;217;198m⣷${script:Esc}[38;2;68;218;199m⣴${script:Esc}[38;2;76;220;202m⣶${script:Esc}[38;2;86;223;205m⣶${script:Esc}[38;2;93;225;207m⣿${script:Esc}[38;2;95;225;208m⣿${script:Esc}[38;2;96;225;208m⠟⠀⠀${script:Esc}[0m",
    "⠀⠀⠀${script:Esc}[38;2;32;163;148m⠘${script:Esc}[38;2;33;169;153m⠿${script:Esc}[38;2;35;177;160m⣿${script:Esc}[38;2;38;185;167m⠟${script:Esc}[38;2;65;217;198m⣡${script:Esc}[38;2;68;218;199m⣾⣿⡿${script:Esc}[38;2;67;218;198m⠱⠟${script:Esc}[38;2;75;220;201m⠛${script:Esc}[38;2;82;222;204m⠛${script:Esc}[38;2;88;223;205m⠋${script:Esc}[38;2;89;224;206m⠁⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;60;216;196m⣰${script:Esc}[38;2;63;217;197m⣿${script:Esc}[38;2;65;217;198m⣿${script:Esc}[38;2;67;218;198m⠋⠀⠀${script:Esc}[38;2;57;215;195m⣿⣿⡇⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;55;215;194m⣿${script:Esc}[38;2;56;215;195m⣿⡇⠀⠀⠀${script:Esc}[38;2;68;218;199m⣿${script:Esc}[38;2;67;218;198m⣿${script:Esc}[38;2;66;218;198m⡇⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;52;214;193m⠹${script:Esc}[38;2;54;214;194m⣿${script:Esc}[38;2;57;215;195m⣿${script:Esc}[38;2;63;217;197m⣦${script:Esc}[38;2;73;219;201m⣤${script:Esc}[38;2;75;220;201m⣾⣿⡿${script:Esc}[38;2;69;218;199m⠁⠀⠀⠀⠀⠀${script:Esc}[0m",
    "⠀⠀⠀⠀⠀⠀⠀${script:Esc}[38;2;55;215;194m⠈${script:Esc}[38;2;60;216;196m⠻${script:Esc}[38;2;65;217;198m⠿${script:Esc}[38;2;72;219;200m⠿${script:Esc}[38;2;75;220;201m⠿⠋⠀⠀⠀⠀⠀⠀⠀${script:Esc}[0m"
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

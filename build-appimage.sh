#!/bin/sh
set -eu
cd "$(dirname "$0")"
case "${1:-$(uname -m)}" in
  amd64|x86_64) arch=x86_64; goarch=amd64 ;;
  arm64|aarch64) arch=aarch64; goarch=arm64 ;;
  *) echo 'Usage: sh build-appimage.sh [amd64|arm64]' >&2; exit 2 ;;
esac
tool=${APPIMAGETOOL:-appimagetool}
command -v "$tool" >/dev/null || { echo 'Install appimagetool or set APPIMAGETOOL' >&2; exit 1; }
mkdir -p dist
dir=$(mktemp -d "${TMPDIR:-/tmp}/bjtu.XXXXXXXX")
trap 'rm -rf -- "$dir"' EXIT
app="$dir/BJTU-Course.AppDir"
mkdir -p "$app/usr/bin"
if [ -n "${LINUX_BINARY:-}" ]; then
  cp "$LINUX_BINARY" "$app/usr/bin/bjtu-course"
else
  CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$app/usr/bin/bjtu-course" .
fi
cat > "$app/AppRun" <<'EOF'
#!/bin/sh
exec "$(dirname "$0")/usr/bin/bjtu-course" "$@"
EOF
chmod 755 "$app/AppRun" "$app/usr/bin/bjtu-course"
cat > "$app/bjtu-course.desktop" <<'EOF'
[Desktop Entry]
Type=Application
Name=BJTU Course
Name[zh_CN]=选课助手
Exec=bjtu-course
Icon=bjtu-course
Categories=Education;
Terminal=false
EOF
cp bjtu-course.png "$app/bjtu-course.png"
set -- "$app" "$PWD/dist/BJTU-Course-$arch.AppImage"
if [ -n "${RUNTIME_FILE:-}" ]; then set -- --runtime-file "$RUNTIME_FILE" "$@"; fi
ARCH="$arch" "$tool" "$@"

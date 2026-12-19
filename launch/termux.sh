#!/data/data/com.termux/files/usr/bin/sh
set -eu
url='https://coneldiablo.github.io/ice/?go'
if [ "$#" -gt 0 ]; then
    case "$1" in
      'https://coneldiablo.github.io/ice/#'*) url="$1" ;;
      *) echo 'Ожидается приглашение reChat от создателя комнаты.' >&2; exit 1 ;;
    esac
fi
if command -v termux-open-url >/dev/null 2>&1; then
    exec termux-open-url "$url"
fi
exec am start -a android.intent.action.VIEW -d "$url"

#!/usr/bin/env bash
# Uploads the screenshots that a Markdown file shows, `![alt](/tmp/evidence/x.png)`,
# and puts their URLs in it. One that cannot be uploaded leaves its text and its
# name, and a note at the end. That never fails the run: the images are also in its
# artifact.
# Usage: IMAGES_TOKEN=... upload-images.sh FILE.md
#
# The app cannot do this: GitHub refuses its token here, and takes a person's
# (https://github.com/cli/cli/issues/14309). This is the request that `gh --attach`
# makes. `gh` would also write the text, in the name of the token's owner.
set -euo pipefail

file=${1:?usage: upload-images.sh FILE.md}
body=$(cat "$file")
failed=false

upload() {
  curl --silent --show-error --fail-with-body --max-time 60 \
    --header @<(printf 'Authorization: Bearer %s\n' "$IMAGES_TOKEN") \
    --header 'Content-Type: application/octet-stream' \
    --data-binary "@$1" \
    "https://uploads.github.com/user-attachments/assets?name=${1##*/}&content_type=image/png&repository_id=$GITHUB_REPOSITORY_ID"
}

for image in $(grep -oP '\]\(\K/tmp/evidence/[\w.-]+\.png(?=\))' "$file" | sort -u); do
  if answer=$(upload "$image") && url=$(jq -er .url <<<"$answer"); then
    body=${body//"]($image)"/"]($url)"}
  else
    echo "::warning::Could not upload ${image##*/}. ${answer:-}"
    failed=true
    body=$(sed -E "s#!\[([^]]*)\]\(${image//./\\.}\)#\1 (\`${image##*/}\`)#g" <<<"$body")
  fi
done

if $failed; then
  body+=$'\n\nSome images could not be uploaded. [What to do](https://github.com/emepetres/factory/blob/main/docs/maintaining.md#the-images-token).'
fi
printf '%s\n' "$body" > "$file"

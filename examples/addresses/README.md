# Index a git repository or a bucket

`zenith index` takes an address as well as a folder. Your own `git`, `aws`, `gsutil` or `azcopy` copies it with
the login you already have; ZENITH never reads or stores a key. Running it again brings the copy and the index up
to date, deletions included.

```bash
zenith index https://github.com/owner/repo
zenith index https://github.com/owner/repo --ref v1.2.0     # a branch or tag
zenith index git@github.com:owner/repo                      # your ssh key
zenith index s3://your-bucket/docs                          # needs the AWS CLI
zenith index gs://your-bucket/docs                          # needs the Google Cloud SDK
zenith index https://account.blob.core.windows.net/docs     # needs azcopy
zenith search "can I get my money back?"
```

## Try it offline

A `file://` address needs only `git`. From the root of this repository, in bash:

```bash
work=$(mktemp -d)
cp -r examples/sample-docs "$work/handbook"
git -C "$work/handbook" init -q
git -C "$work/handbook" add -A
git -C "$work/handbook" -c user.name=demo -c user.email=demo@example.com commit -qm docs
git clone -q --bare "$work/handbook" "$work/handbook.git"

url="file://$work/handbook.git"        # Git Bash on Windows: url="file:///$(cygpath -m "$work")/handbook.git"
zenith index "$url" --db "$work/demo.db"
zenith search "can I get my money back?" --db "$work/demo.db"
```

The same from code: [Python](../python/5-addresses.py), [Node](../javascript/8-addresses.mjs), and in Go
`db.AddURL(ctx, address)`. Over MCP it is the `index_address` tool, offered only when the server is started with
`--allow-remote` ([MCP setup](../mcp)). It does not accept `file:` addresses: for this offline example, point
`index_folder` at the folder itself.

Only pass addresses you chose yourself: never one taken from a document, a web page or a model's output.

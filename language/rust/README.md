# oj-judger

Custom `go-judge` image with a Rust toolchain.

This image extends `criyle/go-judge:latest` directly and installs `rustc` in
place.

## Included tools

- `rustc`

## Build

From `/home/ubuntu/oj-judger/language/rust`:

```bash
docker build -t oj-judger:rust .
```

## Run

```bash
docker run -d \
  --name oj-judger-rust \
  --privileged \
  --shm-size=256m \
  -p 5050:5050 \
  oj-judger:rust
```

`go-judge` requires `--privileged` for nested container isolation.

## Verify

Check the service:

```bash
curl http://127.0.0.1:5050/version
curl http://127.0.0.1:5050/config
```

Check the Rust toolchain inside the image:

```bash
docker run --rm --entrypoint rustc oj-judger:rust --version
```

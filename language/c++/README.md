# oj-judger

Custom `go-judge` image with a C++ toolchain.

This image extends `criyle/go-judge:latest` directly and installs the C++
compilation environment in place.

## Included tools

- `g++`
- `gcc`
- `make`
- standard C/C++ headers and libraries from `build-essential`

## Build

From `/home/ubuntu/oj-judger/c++`:

```bash
docker build -t oj-judger:cpp .
```

## Run

```bash
docker run -d \
  --name oj-judger \
  --privileged \
  --shm-size=256m \
  -p 5050:5050 \
  oj-judger:cpp
```

`go-judge` requires `--privileged` for nested container isolation.

## Verify

Check the service:

```bash
curl http://127.0.0.1:5050/version
curl http://127.0.0.1:5050/config
```

Check the C++ toolchain inside the image:

```bash
docker run --rm --entrypoint g++ oj-judger:cpp --version
```

## Notes

- Port `5050` is the HTTP API.
- Ports `5051` and `5052` are also exposed by `go-judge`.
- This project only builds the judge image; submission orchestration still needs to be implemented by the caller.

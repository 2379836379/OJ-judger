FROM criyle/go-judge:latest

ENV DEBIAN_FRONTEND=noninteractive
WORKDIR /opt

RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        bash \
        build-essential \
        ca-certificates \
    && rm -rf /var/lib/apt/lists/*

EXPOSE 5050/tcp 5051/tcp 5052/tcp

ENTRYPOINT ["./go-judge"]

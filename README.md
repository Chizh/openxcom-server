# openxcom-server

A small relay server for two-player online battles in OpenXcom: the
point-buy deathmatch mode of [Chizh/OpenXcom](https://github.com/Chizh/OpenXcom)
(branch `network`).

One player opens a room and gets a short code, for example `K7RQX`. The
other player joins with that code. From then on the server passes
everything one game sends to the other: the alien army, the generated
battle, and the battle state at the end of each turn. The server knows
nothing about the game itself, so it keeps working when the game changes.

If a player loses the connection, messages for them wait in the room.
Joining again with the same code picks the game up where it stopped.
Empty rooms are closed after `ROOM_TTL` (30 minutes by default).

## Running it

With Docker Compose:

```sh
git clone https://github.com/Chizh/openxcom-server.git
cd openxcom-server
docker compose up -d
```

Or with plain Docker:

```sh
docker build -t openxcom-server .
docker run -d --restart unless-stopped -p 7777:7777 --name openxcom-server openxcom-server
```

The server listens on TCP port 7777. Open that port on the host's
firewall, and on the router if the server runs at home. The image is
about 3 MB and runs as an unprivileged user.

Settings, given as environment variables or flags:

| Variable   | Flag        | Default | Meaning |
|------------|-------------|---------|---------|
| `LISTEN`   | `-listen`   | `:7777` | Address and port to listen on |
| `ROOM_TTL` | `-room-ttl` | `30m`   | How long an empty room waits for its players |

Without Docker, use Go 1.22 or newer: `go run .`

## Playing

Both players need the same build of the game with network play.

1. Player 1 (X-COM): **New Battle**, pick the mission and terrain, click
   the player button in the bottom right until it shows **Network**, then
   **OK**. Enter the server address (for example
   `myserver.example.com:7777`), press **Host**, buy the X-COM squad and
   tell your friend the room code shown on the waiting screen.
2. Player 2 (aliens): **New Battle → Network → OK**, enter the same server
   address and the room code, press **Join** and buy the alien force.
3. The battle starts. At the end of each turn the battle is sent to the
   opponent, who plays their turn. Leaving the battle (abort, or **Leave
   battle** on the waiting screen) gives the win to the opponent.

To type in a field, click it and press Enter when done. The last server
and room code are remembered in `network.cfg` in the user folder.

## Protocol

TCP. Every message is a frame: a 4-byte big-endian length, then the
payload. The payload's first line is the command; anything after the
first `\n` is the body, which may hold any bytes. A frame may be at most
64 MB.

| From   | Command       | Meaning |
|--------|---------------|---------|
| client | `HELLO 1`     | Must be first; `1` is the protocol version |
| server | `WELCOME 1`   | Answer to `HELLO` |
| client | `HOST`        | Open a new room |
| client | `JOIN <code>` | Take the free place in a room |
| server | `ROOM <code> host\|guest` | You are in the room, in this role |
| server | `PEER_JOINED` | Both players are in the room |
| server | `PEER_LEFT`   | The other player disconnected |
| client | `SEND` + body | Pass the body to the other player |
| server | `DATA` + body | A body sent by the other player |
| client | `PING`        | Keep-alive; the server answers `PONG` |
| server | `ERROR <reason>` | `version`, `no-such-room`, `room-full`, `not-in-room`, `frame-too-big`, `unknown-command` |

A connection that is silent for 2 minutes is dropped, so clients send
`PING` every few seconds.

## Development

```sh
go test ./...
# or without Go installed:
docker run --rm -v "$PWD":/src -w /src golang:1.22-alpine go test ./...
```

---

## Кратко по-русски

Сервер-ретранслятор для сетевой игры вдвоём в OpenXcom. Один игрок
открывает комнату и получает код, второй входит по коду, дальше сервер
пересылает ходы между играми.

Запуск: `docker compose up -d`. Сервер слушает TCP-порт 7777, его нужно
открыть в файрволе.

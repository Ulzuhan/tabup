# Despliegue y operación

TabUp conserva datos duraderos en SQLite y fotos de recibos en disco. Debe ejecutarse como **una sola instancia** detrás de un proxy HTTPS: SQLite, el freno de credenciales y el estado de sesión son locales al proceso.

## Docker Compose

1. Copia `.env.example` a `.env`. Sin nada más, la aplicación funciona con sus propias cuentas; con las cuatro variables OIDC fijadas, entrar es cosa del proveedor (cualquier OIDC estándar: Authentik, Keycloak, Zitadel, Auth0…).
2. Ejecuta `docker compose up -d --build`.
3. Publica únicamente el proxy TLS; Compose enlaza la aplicación a `127.0.0.1:3457`.
4. Con proveedor: `TABUP_ENROLL_URL` decide dónde se pide cuenta. Sin fijarla no se ofrece el botón —que es lo correcto si tu proveedor no tiene alta autoservicio— y con ella aparece en la portada y en cada invitación.
5. `TABUP_ACCOUNT_URL` es la página de la cuenta en tu proveedor (Authentik: `/if/user/`). Correo, contraseña y segundo factor son suyos; sin esta variable la aplicación no enlaza a ninguna parte y quien quiera cambiar su contraseña tiene que saberse la dirección de memoria.

El contenedor corre como UID 10001, sin capacidades, con raíz de solo lectura y un volumen escribible para la base y los recibos. El esquema se crea o completa solo al arrancar; nunca destruye una base existente.

**Con cuentas propias, la primera entra siempre** —sin eso una instalación nueva no podría inicializarse— y es el admin: el único que ve y resuelve las solicitudes de cuenta. Eso corta en las dos direcciones: una instancia recién levantada y ya pública es de quien llegue primero. Crea la primera cuenta antes de darle nombre público.

**Con un proveedor de identidad no hay admin.** Ese papel existe para dejar entrar a la gente y nada más, así que delegando la identidad desaparece entero: no hay panel, ni solicitudes, ni contraseñas que reponer desde dentro. Los fallos del servidor van al log del contenedor (`docker logs`) además de a su tabla. Y añade `TABUP_ENROLL_URL` con el flujo de alta de tu proveedor, o quien llegue sin cuenta no verá dónde pedirla.

## Proxy inverso

El proxy debe reemplazar —no anexar desde el cliente— `X-Forwarded-For`, `X-Forwarded-Host` y `X-Forwarded-Proto`. El guardián de origen compara contra `Host`; si tu proxy lo reescribe con un nombre interno, fija `TABUP_PUBLIC_HOST`.

```nginx
location / {
  client_max_body_size 13m;   # las subidas de recibos aceptan hasta 12 MiB
  proxy_set_header X-Forwarded-For $remote_addr;
  proxy_set_header X-Forwarded-Host $host;
  proxy_set_header X-Forwarded-Proto https;
  proxy_pass http://127.0.0.1:3457;
}
```

## systemd

TabUp es un único binario Go con la interfaz dentro: no hay Node en el servidor. Compílalo (`npm ci && npm run build`, que deja la interfaz en `internal/web/dist`, y después `CGO_ENABLED=0 go build -trimpath -o tabup ./cmd/tabup`) e instálalo en `/usr/local/bin/tabup`. Crea el usuario `tabup`, `/var/lib/tabup` con modo `0700` y `/etc/tabup.env` con modo `0600`. Copia `deploy/tabup.service`, `systemctl daemon-reload` y habilita la unidad.

## Memoria y subidas de recibos

La imagen incluye `GOMEMLIMIT=640MiB` como objetivo de memoria del recolector de Go para un contenedor de 1 GiB. Se puede ajustar por entorno y, con el binario de systemd, en `/etc/tabup.env`. El proceso puede superar el objetivo al descodificar una foto. Dimensiona el límite del contenedor por separado.

TabUp admite hasta cuatro cuerpos de subida en memoria. El descodificador reparte un presupuesto de 256 MiB por orden de espera. Una foto cuyo trabajo estimado supere ese presupuesto se procesa sola. Se rechazan imágenes con lados de más de 65.535 píxeles, más de 256 MiB de píxeles estimados o un coste conjunto estimado superior a 768 MiB. La interfaz admite hasta 10 MiB por foto y la API conserva el límite de 12 MiB.

Al interrumpir una subida, vuelve a enviarla. Sólo se publica el JPEG completo tras comprobar de nuevo el acceso y el estado del grupo. Los ficheros temporales `.part` que deje un cierre brusco los retira el barrido de huérfanos. La reanudación de una subida se hace desde el inicio del archivo.

## Datos y backups

La base guarda cuentas, viajes, gastos y sesiones; los recibos viven como ficheros bajo `TABUP_DATA_DIR/receipts/`, nunca en la base. Las fotos se re-codifican al subirse, lo que además elimina EXIF y GPS antes de guardarlas.

No copies sólo `tabup.db` mientras el servicio escribe en modo WAL. `tabup backup-db [directorio]` toma una instantánea con la API de copia de SQLite, la verifica con `integrity_check` antes de rotar nada, la comprime, retira las fotos sin gasto de más de un día (lo que el servidor ya hace a las seis horas), archiva también `receipts/` y rota copias (`TABUP_BACKUP_DIR`, por defecto `~/backups/tabup`; `TABUP_BACKUP_KEEP`, 14; `TABUP_BACKUP_REMOTE`, un destino de `rsync`). Todo lo que escribe es legible sólo por su dueño. Lee `TABUP_DB` y `TABUP_DATA_DIR` como el servidor, así que con systemd:

```sh
sudo -u tabup env TABUP_DB=/var/lib/tabup/tabup.db TABUP_DATA_DIR=/var/lib/tabup \
  tabup backup-db /var/backups/tabup
```

En el contenedor, el binario es el mismo (`docker compose exec tabup tabup backup-db /data/backups`); el usuario no tiene `HOME`, así que el directorio se indica siempre, y `rsync` no está en la imagen.

`tabup reset-password --list` lista las cuentas y `tabup reset-password <correo> [contraseña]` pone una nueva (generada e impresa una vez si no se da) y cierra todas sus sesiones. Con proveedor de identidad no sirve: esas cuentas no tienen contraseña aquí, y lo dice.

## Antes de desplegar

`npm ci`, `npm run lint`, `npm run typecheck`, `npm run build`, `go vet ./...`, `go test -race ./...`, `go build -o build/tabup ./cmd/tabup`, `./scripts/run-suites.sh`, `npm run test:identity`, `npm run test:backchannel`, `npm run test:restart`, `docker compose config -q`.

`test:identity` va aparte porque es la única suite que necesita el proveedor configurado: si despliegas con OIDC, es la que comprueba lo que cambia por tenerlo.

### Prueba de vuelta y carril del CD de KaiCorp

Cada candidata se prueba contra la release que el host de KaiCorp estará
ejecutando cuando la reciba, y la publicación se detiene si falla. El detalle
está en [`release/README.md`](release/README.md).

- `scripts/rollback-baseline.py` resuelve la release anterior y verifica su
  ejecución firmada.
- `deploy/rehearsal/rehearsal.sh` ensaya anterior → candidata → anterior sobre
  una misma base SQLite sintética, en amd64 y arm64, antes de crear el índice.
- La etiqueta `io.kaicorp.tabup.rollback-image` nombra la anterior. El host solo
  despliega solo si coincide con lo que corre.
- `release/deploy.json` decide el carril: cualquier cambio en `internal/db/`
  obliga a `manual`.

El contenedor responde en `/healthz` con 200 solo si la base contesta. Lo usan
el `HEALTHCHECK` y las sondas del CD.

## Release automática semanal

El primer intento programado indica en el resumen la demora aproximada
respecto al lunes a las 14:17 UTC. Antes de repetir una ejecución compara
la hora de creación del evento con la hora de inicio del trabajo.

Solo `release` puede abrir una PR. Con una política `manual` válida y un
motivo en `release/deploy.json`, un cambio de imagen devuelve `manual` y
explica la revisión pendiente. `skip` indica por qué se omite la entrega.
Ninguno de estos resultados solicita un token de escritura. Un ensayo
explícito comprueba el acceso de lectura. Una política inválida o un
control fallido siguen dando error. Antes de etiquetar se comprueba la
política del commit de la versión y de la punta de `main` descargada.

`release-auto.yml` mira qué ha entrado en `main` desde
el último tag. Hay release si se cumple todo esto:

- cada commit es una actualización que Renovate mergeó solo tras el CI
  obligatorio, o un PR que solo toca ficheros que no llegan a la imagen;
- alguno cambia algo más que `.github/` y esos ficheros;
- ninguno toca `release/` ni la persistencia (`internal/db/`);
- `release/deploy.json` dice `auto` y el CI de `main` está en verde.

En ese caso, la App `kaicorp-release` abre «Preparar vX.Y.Z» con el parche
siguiente (`package.json` y `package-lock.json` y `CHANGELOG.md`) y lo deja en auto-merge. Cuando el CI de
`main` termina en verde sobre ese commit, la App crea el tag y `docker.yml` lo publica
como cualquier release. El CD de KaiCorp lo despliega solo, porque es un parche.

Los ficheros que no llegan a la imagen (`OUTSIDE_IMAGE`, en
`scripts/release-auto.py`) son los que no pueden cambiar ni los bytes ni las
etiquetas de lo que se publica:

- `renovate.json` y la propia release automática: su workflow,
  `scripts/release-auto.py`, sus pruebas y este documento;
- las pruebas y lo que solo ellas usan: `**/*_test.go`, los `testdata/` de
  `internal/balances`, `internal/receipts` e `internal/recurring`, `scripts/tests/`,
  `scripts/test-*`, `scripts/run-suites.sh`, `scripts/fake-frankfurter.mjs` y
  `ci.yml`, que aquí no construye nada (`docker.yml` publica por su cuenta). El
  `testdata/` de `internal/db/` no entra: `rollback-baseline.py` vigila todo
  `internal/db/` como persistencia;
- la documentación: `README.md` y `docs/`.

Una prueba puede decidir **si** se publica (el CI de `main` tiene que estar en
verde), nunca **qué** se publica. Lo vigilan dos pruebas:

- **La de la etapa final del `Dockerfile`:** comprueba fichero a fichero que
  ninguno llega a ella. `go build` nunca compila un `_test.go` ni mira dentro de
  `testdata/`, y otra prueba comprueba que ningún `go:embed` los recoja.
- **La de la ruta de build:** recorre lo que ejecutan `docker.yml` y las líneas
  `RUN` del `Dockerfile`, y los ficheros y directorios que eso nombra, como
  `scripts/rollback-baseline.py`, el ensayo de `deploy/rehearsal/` o
  `internal/db/`. Sigue también rutas con variable, `npm run` y `go test`. Falla
  si algo de ello está en la lista.

Un PR humano que solo toca `OUTSIDE_IMAGE` no frena la release. Cualquier otro
commit humano, también un PR de Renovate mergeado a mano o un commit sin PR, para
la release automática hasta el siguiente tag: esa release la prepara una persona.
El job queda en verde y dice por qué. Sale en rojo, y GitHub avisa, cuando el CI
de `main` está en rojo, hay una versión preparada sin tag, sigue abierto un PR de
release o un cambio toca `release/` o la persistencia.

Una ejecución a mano (`workflow_dispatch`) es un ensayo salvo que se desmarque
`dry_run`: decide, prueba el token de la App y no abre nada. La clave de la App
vive en el entorno `release`, que solo admite `main`. Para parar las releases
automáticas, `gh workflow disable release-auto.yml` y cerrar el PR de release si
hay uno abierto.

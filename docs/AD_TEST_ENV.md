# 🧪 Active Directory test environment (Samba AD DC)

> **Files**: `Dockerfile.samba-ad` and `provision-ad.sh` (repository root),
> this guide in `docs/`.
>
> This test AD is used by the Go integration tests (`testcontainers-go`), the
> manual CLI/UI tests and daily development. It is a **real Active Directory**
> (Samba 4): LDAP, LDAPS, Kerberos, DNS, GPO, fine-grained password policies,
> AD schema.

---

## 1. What the image contains

| Item | Detail |
|---|---|
| Base | Ubuntu 24.04 (LTS) |
| Engine | Samba 4.19 (*domain controller* role), Winbind, Kerberos, BIND9 (tools), `ldap-utils`, OpenSSL |
| Main domain | **`EDUSYNC.LOCAL`** (same realm, NetBIOS `EDUSYNC`) |
| Secondary domain | **`ANNEXE.LOCAL`** (optional, variable `PROVISION_ANNEXE=1`) |
| Provisioning | `provision-ad.sh` (ENTRYPOINT), on the **first** start only |
| Exposed ports | 389, 636, 88/tcp+udp, 53/tcp+udp, 445 |
| Health | `HEALTHCHECK` = `samba-tool domain level show` **and** port 389 reachable |

---

## 2. Requirements

* Docker installed with the daemon running (`docker version` answers).
* **`--cap-add SYS_ADMIN` is mandatory** (see §11): Samba writes NT ACLs
  (`security.*` xattrs) on the SYSVOL share during the provisioning.

---

## 3. Build the image

```bash
docker build -f Dockerfile.samba-ad -t edusync-ad-samba .
```

* First build: 2 to 5 min (download of the Samba packages).
* Next builds: a few seconds (cached apt layer).

---

## 4. Start the test domain

```bash
docker run -d \
  --name edusync-ad-test \
  --hostname edusync-dc \
  --cap-add SYS_ADMIN \
  -p 10389:389   \
  -p 10636:636   \
  -p 10888:88/udp \
  -p 10088:88/tcp \
  -p 10445:445   \
  -p 10053:53/udp \
  -p 10053:53/tcp \
  edusync-ad-samba
```

Wait for the end of the provisioning:

```bash
docker logs -f edusync-ad-test | grep --line-buffered "Samba AD DC ready"
# or simply:
docker logs edusync-ad-test | tail -20
```

**The provisioning is finished when the last line is exactly:**

```
Samba AD DC ready
```

| Step | Measured time (see §13) |
|---|---|
| First start (provisioning + 50 accounts + GPO + PSO) | **45 to 50 s** |
| New start / `docker restart` (already provisioned) | **2 to 5 s** |

| Host port | Container port | Service |
|---|---|---|
| 10389 | 389 | LDAP (clear text + StartTLS) |
| 10636 | 636 | **LDAPS** (self-signed certificate) |
| 10088 / 10888 | 88/tcp / 88/udp | Kerberos (KDC) |
| 10053 | 53/tcp + 53/udp | Domain DNS (zone `EDUSYNC.LOCAL`) |
| 10445 | 445 | SMB/CIFS (SYSVOL, NETLOGON) |

> The host port numbers (10389, 10636…) are up to you: only the "container
> port" column is fixed.

---

## 5. Environment variables

| Variable | Default | Role |
|---|---|---|
| `AD_REALM` | `EDUSYNC.LOCAL` | Realm/domain to provision |
| `AD_ADMIN_PASSWORD` | `TestPass123` | Password of the `Administrator` account |
| `AD_DOMAIN` | first component of the realm | NetBIOS name (`EDUSYNC`) |
| `PROVISION_ANNEXE` | `0` | `1` → provisions the **second domain** `ANNEXE.LOCAL` (see §8) |
| `PROVISION_FORCE` | `0` | `1` → recreates the test objects even if they exist |
| `DNS_FORWARDER` | *(the one found during the provisioning)* | Forces `dns forwarder` in `smb.conf` (e.g. `1.1.1.1`) |

Example:

```bash
docker run -d --name ad-custom --hostname ad-dc --cap-add SYS_ADMIN \
  -e AD_ADMIN_PASSWORD='Admin2026!' -e DNS_FORWARDER=1.1.1.1 \
  -p 10389:389 -p 10636:636 edusync-ad-samba
```

> ⚠️ If `AD_ADMIN_PASSWORD` changes, **the healthcheck still works** (it does
> not depend on any credentials), but every example command of this guide must
> use the new password.

---

## 6. Checks

### 6.1 Health

```bash
docker inspect -f '{{.State.Health.Status}}' edusync-ad-test   # → healthy
docker inspect -f '{{.State.Health.Log}}'   edusync-ad-test    # last checks
```

### 6.2 Clear-text LDAP (port 389)

**Anonymous access is refused**: always give credentials.

```bash
# 25 students
ldapsearch -x -H ldap://localhost:10389 \
  -D "Administrator@EDUSYNC.LOCAL" -w TestPass123 \
  -b "DC=EDUSYNC,DC=LOCAL" "(objectClass=user)" dn | grep -c "^dn: CN=eleve"

# 25 staff members
ldapsearch -x -H ldap://localhost:10389 \
  -D "Administrator@EDUSYNC.LOCAL" -w TestPass123 \
  -b "DC=EDUSYNC,DC=LOCAL" "(objectClass=user)" dn | grep -c "^dn: CN=perso"

# 5 test OUs (+ "Domain Controllers", created by Samba)
ldapsearch -x -H ldap://localhost:10389 \
  -D "Administrator@EDUSYNC.LOCAL" -w TestPass123 \
  -b "DC=EDUSYNC,DC=LOCAL" -s one "(objectClass=organizationalUnit)" ou
```

Expected result: `25`, `25`, then

```
ou: Groupes
ou: Domain Controllers
ou: Personnels
ou: Services
ou: Eleves
ou: Archive
```

DN of an account (predictable, `CN` = `sAMAccountName`):

```
CN=eleve01,OU=Eleves,DC=EDUSYNC,DC=LOCAL
CN=perso01,OU=Personnels,DC=EDUSYNC,DC=LOCAL
CN=Classe_6e_A,OU=Groupes,DC=EDUSYNC,DC=LOCAL
```

From **inside** the container, use `ldap://127.0.0.1:389` (or
`ldaps://localhost:636`):

```bash
docker exec edusync-ad-test ldapsearch -x -H ldap://127.0.0.1:389 \
  -D "Administrator@EDUSYNC.LOCAL" -w TestPass123 \
  -b "DC=EDUSYNC,DC=LOCAL" "(sAMAccountName=eleve01)" dn givenName surname
```

### 6.3 Anonymous access (refused on purpose)

```bash
ldapsearch -x -H ldap://localhost:10389 \
  -b "DC=EDUSYNC,DC=LOCAL" "(sAMAccountName=eleve01)" dn
```

```
result: 1 Operations error
text: 00002020: Operation unavailable without authentication
```

### 6.4 LDAPS (port 636)

```bash
docker exec edusync-ad-test ldapsearch -x -H ldaps://localhost:636 \
  -D "Administrator@EDUSYNC.LOCAL" -w TestPass123 \
  -b "DC=EDUSYNC,DC=LOCAL" "(objectClass=user)" dn | grep -c "^dn: CN=eleve"
# → 25   (the container already trusts its own CA, see §7)
```

### 6.5 `samba-tool`

```bash
docker exec edusync-ad-test samba-tool user list | sort | head
docker exec edusync-ad-test samba-tool ou list
docker exec edusync-ad-test samba-tool group list | grep -E 'Classe_|RBAC_|^(IT|Enseignants|Administration)$'
docker exec edusync-ad-test samba-tool group listmembers Classe_6e_A
docker exec edusync-ad-test samba-tool gpo listall
docker exec edusync-ad-test samba-tool gpo getlink "OU=Eleves,DC=EDUSYNC,DC=LOCAL"
docker exec edusync-ad-test samba-tool domain passwordsettings show
docker exec edusync-ad-test samba-tool domain passwordsettings pso list
docker exec edusync-ad-test samba-tool domain passwordsettings pso show-user eleve01
docker exec edusync-ad-test samba-tool dbcheck
```

> `samba-tool` works directly on the AD database of the container: no
> authentication is needed inside the container.

### 6.6 Kerberos

```bash
docker exec -it edusync-ad-test bash -c \
  'echo TestPass123 | kinit Administrator@EDUSYNC.LOCAL && klist'
```

```
Default principal: Administrator@EDUSYNC.LOCAL
krbtgt/EDUSYNC.LOCAL@EDUSYNC.LOCAL
```

---

## 7. LDAPS: self-signed certificate

| Item | Value |
|---|---|
| Certificate | `/var/lib/samba/private/tls/cert.pem` (self-signed, RSA 2048, 10 years) |
| Private key | `/var/lib/samba/private/tls/key.pem` |
| **CA** | `/var/lib/samba/private/tls/ca.pem` (copy of the certificate itself) |
| Issued for | `CN=<hostname>` + `subjectAltName`: `DNS:<hostname>`, `DNS:localhost`, `DNS:edusync-dc`, `DNS:EDUSYNC.LOCAL`, `DNS:edusync.local`, `IP:127.0.0.1`, `IP:<container IP>` |
| Settings | `tls enabled = yes` + the 3 paths above in `smb.conf` `[global]` |
| System store | `/usr/local/share/ca-certificates/edusync-ad.crt` (the container trusts its CA) |

### 7.1 Extract the CA for outside clients

```bash
docker cp edusync-ad-test:/var/lib/samba/private/tls/ca.pem ./edusync-ad-ca.pem
```

### 7.2 Trust the CA

**OpenLDAP (`ldapsearch`, `ldapmodify`):**

```bash
# method 1: explicit CA (recommended)
LDAPTLS_CACERT=./edusync-ad-ca.pem ldapsearch -x -H ldaps://localhost:10636 \
  -D "Administrator@EDUSYNC.LOCAL" -w TestPass123 \
  -b "DC=EDUSYNC,DC=LOCAL" "(objectClass=user)" dn | grep -c "^dn: CN=eleve"

# method 2: disable the verification (throwaway tests only)
LDAPTLS_REQCERT=never ldapsearch -x -H ldaps://localhost:10636 \
  -D "Administrator@EDUSYNC.LOCAL" -w TestPass123 -b "DC=EDUSYNC,DC=LOCAL" dn

# method 3: trust it system-wide (Linux)
sudo cp ./edusync-ad-ca.pem /usr/local/share/ca-certificates/edusync-ad-ca.crt
sudo update-ca-certificates
```

**Go (go-ldap v3):**

```go
pool := x509.NewCertPool()
pem, err := os.ReadFile("edusync-ad-ca.pem")
if err != nil {
    return fmt.Errorf("ad: load the CA: %w", err)
}
if !pool.AppendCertsFromPEM(pem) {
    return fmt.Errorf("ad: invalid CA")
}
tlsCfg := &tls.Config{
    RootCAs:    pool,
    ServerName: "edusync-dc", // or "localhost" when connecting through a published port
}
// LDAP := fmt.Sprintf("ldaps://localhost:%d", mappedPort)
```

> While starting the tests, `InsecureSkipVerify: true` is acceptable **only**
> to validate the LDAP path before the CA is loaded.

### 7.3 Check the certificate from the host

```bash
echo | openssl s_client -connect 127.0.0.1:10636 -CAfile ./edusync-ad-ca.pem 2>/dev/null | grep "Verify return code"
# → Verify return code: 0 (ok)
```

---

## 8. Second domain `ANNEXE.LOCAL` (multisite tests)

The second domain runs in **a second container** (an AD DC cannot host two
domains):

```bash
docker run -d \
  --name edusync-annexe \
  --hostname annexe-dc \
  --cap-add SYS_ADMIN \
  -e PROVISION_ANNEXE=1 \
  -p 20389:389 -p 20636:636 \
  edusync-ad-samba
```

* Realm: `ANNEXE.LOCAL`, base DN: `DC=ANNEXE,DC=LOCAL`
* Identical: `Administrator` / `TestPass123`, OU tree, 50 accounts, groups,
  GPO, PSOs (the whole data set is duplicated).
* Both containers live side by side without conflict (each container network is
  isolated).

Check:

```bash
docker exec edusync-annexe ldapsearch -x -H ldap://127.0.0.1:389 \
  -D "Administrator@ANNEXE.LOCAL" -w TestPass123 \
  -b "DC=ANNEXE,DC=LOCAL" "(objectClass=user)" dn | grep -c "^dn: CN=eleve"   # → 25
```

---

## 9. Restart, reset, clean-up

| Need | Command |
|---|---|
| Clean restart (idempotent, ~3 s) | `docker restart edusync-ad-test` |
| Recreate the test objects without provisioning again | `docker rm -f edusync-ad-test` then start again, or `-e PROVISION_FORCE=1` |
| Start from scratch (new domain) | `docker rm -f edusync-ad-test` then run the command of §4 again |
| Read the logs | `docker logs -f edusync-ad-test` (the Samba logs go to stdout) |
| Shell in the container | `docker exec -it edusync-ad-test bash` |
| Free the space (image + orphan containers) | `docker rm -f edusync-ad-test edusync-annexe; docker rmi edusync-ad-samba; docker image prune -f` |

The domain data lives in the writable layer of the container: **`docker rm`
erases the domain for good**. To keep a domain between two sessions, mount a
volume on `/var/lib/samba`:

```bash
docker volume create edusync-ad-data
docker run -d --name edusync-ad-test --cap-add SYS_ADMIN \
  -v edusync-ad-data:/var/lib/samba -p 10389:389 -p 10636:636 edusync-ad-samba
```

---

## 10. Use from the Go tests (`testcontainers-go`)

The tests start this container through `internal/testutil`. The settings that
matter:

```go
req := testcontainers.ContainerRequest{
    FromDockerfile: testcontainers.FromDockerFile{
        Dockerfile: "Dockerfile.samba-ad",
        Repo:       ".",
    },
    Hostname:     "edusync-dc",
    CapAdd:       []string{"SYS_ADMIN"}, // required
    ExposedPorts: []string{"389/tcp", "636/tcp", "88/udp", "53/udp", "445/tcp"},
    WaitingFor: wait.ForLog("Samba AD DC ready").
        WithStartupTimeout(3 * time.Minute),
}
```

Values to connect with:

| Field | Value |
|---|---|
| Domain | `EDUSYNC.LOCAL` |
| Base DN | `DC=EDUSYNC,DC=LOCAL` |
| Controller | `edusync-dc` (or `localhost` + published port) |
| LDAP / LDAPS | `ldap://localhost:<mapped port>` / `ldaps://localhost:<mapped port>` |
| Account | `Administrator` / `TestPass123` (bind `Administrator@EDUSYNC.LOCAL`) |
| CA | `ca.pem` fetched with `container.CopyFileFromContainer` |

### Browser tests

`internal/ui/browser_ad_test.go` uses the interface in a real browser, without a
window: sign-in, CSV import, creation, explorer, log, every action of the explorer
on an account, then every page of the menu in French and English. A JavaScript error or a refused request fails the test.

They need the test domain on ports 389 and 636 (`task ad:start`) and Chrome or
Chromium:

```bash
AD_TEST=1 go test -count=1 -run TestBrowser ./internal/ui
```

`EDUSYNC_BROWSER=/path/to/chrome` chooses another browser. Without any browser
the tests are skipped, except in CI, where they fail.

---

## 11. Troubleshooting

### `set_nt_acl … NT_STATUS_ACCESS_DENIED` during the provisioning

```
Provision failed … setsysvolacl … fset_nt_acl returned NT_STATUS_ACCESS_DENIED.
```

**Cause**: `CAP_SYS_ADMIN` is missing → the `security.*` xattrs are refused.
**Fix**: `--cap-add SYS_ADMIN` (or `--privileged`). The script detects an
interrupted provisioning and starts again cleanly the next time.

### `ldap_bind: Strong(er) authentication required (8)`

```
additional info: BindSimple: Transport encryption required.
```

**Cause**: the setting `ldap server require strong auth` is `Yes` (Samba
default). **Fix**: the script writes `ldap server require strong auth = no` to
`smb.conf` (same as the Windows default, "LDAP server signing = None"). If you
edit `smb.conf` by hand, restart: `docker restart edusync-ad-test`.

### Port 53 or 389 already used on the host

```
Bind for 0.0.0.0:53 failed: port is already allocated
```

* `53`: often **systemd-resolved** (`sudo ss -ulnp | grep :53` →
  `127.0.0.53:53`). Do not publish host port 53, or use another number:
  `-p 10053:53` (as §4 does).
* `389`: another directory/AD is already running → change the host port
  (`-p 20389:389`) or stop it.
* None of these ports conflicts **inside** the container: the conflict only
  comes from publishing them (`-p`).

To see what listens on the host:

```bash
sudo ss -tlnp | grep -E ':(53|389|636|445)\b'
```

### DNS resolution and DC discovery

* On every start, `provision-ad.sh` rewrites `/etc/resolv.conf` to `127.0.0.1`
  (the built-in DNS of Samba): the zone `EDUSYNC.LOCAL` (SRV records
  `_ldap._tcp`, `_kerberos._tcp`) is not resolved anywhere else.
* The `samba-tool gpo …` commands use the CLDAP discovery: without this
  resolution they fail with `The object name is not found`.
* From the host, query the published DNS: `dig @127.0.0.1 -p 10053 SRV _ldap._tcp.edusync.local`.

### `samba_dnsupdate: ERROR … Record already exists`

**Harmless**: Samba tries to refresh the DNS records created by the
provisioning (`WERR_DNS_ERROR_RECORD_ALREADY_EXISTS`). It prevents neither the
start nor the tests.

### The container stays `unhealthy` during the first start

Normal: the `HEALTHCHECK` has a `start-period` of 120 s and the provisioning
takes ~45 s. Look for `Samba AD DC ready` instead.

### Clean start after a failed provisioning

```bash
docker rm -f edusync-ad-test       # the partial domain is in the container
docker run ...                     # starts from scratch (§4)
```

The script also cleans up an interrupted provisioning by itself (files in
`/var/lib/samba/private` without the marker `.edusync_provision_ok`).

### Free disk space

```bash
docker ps -a                       # see what is left
docker rm -f edusync-ad-test edusync-annexe
docker rmi edusync-ad-samba
docker image prune -f              # orphan layers
docker system df                   # summary
```

---

## 12. Summary

The names of the OUs, groups and accounts are French on purpose: they are the
data the tests rely on.

| Item | Value |
|---|---|
| Domain (realm) | **`EDUSYNC.LOCAL`** (NetBIOS `EDUSYNC`) |
| Second domain (optional) | **`ANNEXE.LOCAL`** (`PROVISION_ANNEXE=1`) |
| Base DN | **`DC=EDUSYNC,DC=LOCAL`** |
| Controller (hostname) | `edusync-dc` |
| Administrator | **`Administrator@EDUSYNC.LOCAL`** / **`TestPass123`** |
| Test accounts | **50**: `eleve01`…`eleve25` (students, OU=Eleves), `perso01`…`perso25` (staff, OU=Personnels), password `TestPass123`, `userPrincipalName` `…@EDUSYNC.LOCAL`, mail `…@edusync.local` |
| OU tree | `OU=Eleves`, `OU=Personnels`, `OU=Groupes`, `OU=Services`, `OU=Archive` |
| Class groups | `Classe_6e_A`, `Classe_6e_B`, `Classe_5e_A`, `Classe_4e_A`, `Classe_3e_A` (5 students + 4 or 5 teachers each) |
| Department groups | `Enseignants` (12), `Administration` (8), `IT` (5) |
| RBAC delegations | `RBAC_Direction_Tous` (with `RBAC_Scolarite_Eleves` and `RBAC_RH_Personnels` nested), `RBAC_Scolarite_Eleves`, `RBAC_RH_Personnels`, `RBAC_IT_Services`, `RBAC_Lecture_Archive` |
| GPO | `EduSync - Baseline test` (linked to `OU=Eleves`) + the 2 default Windows GPOs |
| PSO | `PSO_Eleves_Standard` (priority 10, 8 chars min, 90 d, lockout 5) on the 5 classes; `PSO_Personnels_Standard` (priority 20, 12 chars min, 180 d) on `Enseignants`, `Administration`, `IT` |
| LDAP / LDAPS ports | **389** / **636** (self-signed certificate) |
| SMB / DNS / Kerberos ports | **445** / **53** (tcp+udp) / **88** (tcp+udp) |
| Anonymous | **Refused** (`Operation unavailable without authentication`) |
| Domain policy | complexity **ON**, history 24, min length 7, min age 1 d, **expiry disabled (0 d)**, lockout disabled |
| Message at the end of the provisioning | `Samba AD DC ready` |

### Expected log of the first start (real excerpt)

```
[provision-ad] Provisioning domain EDUSYNC.LOCAL (NetBIOS domain EDUSYNC, server edusync-dc) ...
[provision-ad] Domain EDUSYNC.LOCAL provisioned (Administrator / TestPass123)
[provision-ad]   OU=[Eleves] created
...
[provision-ad]   Account [CN=eleve24,OU=Eleves,DC=EDUSYNC,DC=LOCAL] created (Éloïse Barthélémy)
...
[provision-ad] Generating the self-signed LDAPS certificate (10 years, RSA 2048)
[provision-ad] LDAPS enabled: port 636 (tls enabled = yes)
[provision-ad] Clear-text LDAP simple bind allowed (ldap server require strong auth = no)
[provision-ad] LDAP answers on port 389
[provision-ad] LDAPS answers on port 636
[provision-ad] DNS resolution: 10.2.0.1 -> 127.0.0.1 (Samba DNS, zone EDUSYNC.LOCAL)
[provision-ad] GPO created: [EduSync - Baseline test] {0F6ABDA9-…}
[provision-ad]   linked to OU=Eleves
[provision-ad] PSO created: [PSO_Eleves_Standard] (priority 10, 8 chars min, lockout 5)
[provision-ad] Test OUs ........... 5/5 (Eleves, Personnels, Groupes, Services, Archive)
[provision-ad] Student accounts ... 25/25 (CN=eleveNN,OU=Eleves,DC=EDUSYNC,DC=LOCAL)
[provision-ad] Staff accounts ..... 25/25 (CN=persoNN,OU=Personnels,DC=EDUSYNC,DC=LOCAL)
[provision-ad] Provisioning finished in 37s
Samba AD DC ready
```

---

## 13. Known state

Validated on **12 October 2026** with `ubuntu:24.04` + `samba 4.19.5`, Docker 29.

**Checks passed** (same commands as the examples above):

| Check | Result |
|---|---|
| `docker build -f Dockerfile.samba-ad` | OK (first attempt) |
| First start → `Samba AD DC ready` | OK in **49 s** |
| `ldapsearch` LDAP 389 (students / staff / OUs) | **25 / 25 / 5** |
| `ldapsearch` LDAPS 636 (students / staff) | **25 / 25** |
| Anonymous access | refused (on purpose) |
| Port 636: certificate + `Verify return code: 0` with the extracted CA | OK |
| Host ports 10389 / 10636 / 10445 reachable | OK |
| `HEALTHCHECK` | `healthy` |
| New start (`docker restart`) | OK in **2 to 5 s**, no object recreated |
| GPO created + linked to `OU=Eleves` | OK |
| 2 PSOs created + applied (`pso show-user eleve01`) | OK |
| Kerberos (`kinit` + SRV `_kerberos._tcp`, `_ldap._tcp`) | OK |
| Second domain `ANNEXE.LOCAL` (`PROVISION_ANNEXE=1`) | OK in 46 s, 25/25 accounts, LDAPS OK |

**Deliberate differences from a Windows Server / from the Samba defaults:**

1. **`ldap server require strong auth = no`**: by default Samba requires TLS or
   SASL (error 8 on a clear-text simple bind); Windows accepts the clear-text
   simple bind. Without this setting, the "LDAP 389 fallback" test
   would be impossible.
2. **Password expiry disabled** (`max-pwd-age = 0` at domain level, instead of
   42 d by default): a container kept in a CI cache must never see its
   passwords expire. The PSOs keep real lifetimes (90 d / 180 d).
3. **Empty GPO `EduSync - Baseline test`**: `samba-tool gpo create` creates the
   object and its SYSVOL structure but no setting; use `samba-tool gpo load` if
   a test must read real ADMX content.
4. **`/etc/resolv.conf` rewritten** to `127.0.0.1` (Samba DNS) on every start;
   the external forwarder stays the one found during the provisioning
   (`dns forwarder` in `smb.conf`, can be overridden with `DNS_FORWARDER`).
5. **`ldbsearch`/`ldbadd` are not installed** (package `ldb-utils`): use
   `ldapsearch` or `samba-tool`.
6. **Harmless log noise**: `samba_dnsupdate … Record already exists` at startup
   (the records already exist since the provisioning).
7. **Task shortcuts**: the `ad:*` tasks of `Taskfile.yml` wrap the most common
   commands of this guide (`task --list` shows them).
8. The default Docker network (bridge) is fine; on a *user-defined* network, the
   built-in DNS of Docker (`127.0.0.11`) and the one of Samba live side by side
   (checked: binding port 53 works in both cases).

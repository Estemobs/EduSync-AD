#!/usr/bin/env bash
# =============================================================================
#  provision-ad.sh — Active Directory test environment (Samba AD DC)
# -----------------------------------------------------------------------------
#  Entrypoint of the container built from Dockerfile.samba-ad.
#
#  On the first start of the container:
#    1. provisions the EDUSYNC.LOCAL domain (same realm);
#    2. creates the OU tree: Eleves, Personnels, Groupes, Services, Archive;
#    3. creates 50 deterministic test accounts (25 students + 25 staff,
#       French names with accents, sAMAccountName eleveNN / persoNN);
#    4. creates the groups (5 classes, 3 departments, 5 RBAC delegations) and
#       computes the memberships (students -> class, staff -> department);
#    5. generates a self-signed certificate and enables LDAPS on port 636;
#    6. starts Samba AD DC then creates the test GPOs and the fine-grained
#       password policies (PSO);
#    7. ends with the exact message: "Samba AD DC ready".
#
#  The script is idempotent: it runs on every start, finds what already
#  exists and only recreates what is missing (a new run must not fail).
#
#  Environment variables read:
#    AD_REALM            domain/realm to provision (default: EDUSYNC.LOCAL)
#    AD_ADMIN_PASSWORD   password of the Administrator account (default: TestPass123)
#    AD_DOMAIN           NetBIOS name (default: first component of the realm)
#    PROVISION_ANNEXE=1  provisions the second test domain ANNEXE.LOCAL:
#                        to start in a second container (multisite tests,
#                        see docs/AD_TEST_ENV.md)
#    PROVISION_FORCE=1   recreates the test objects even if they already exist
#    DNS_FORWARDER       forces "dns forwarder" in smb.conf (default: auto)
#
#  WARNING: the Samba AD provisioning writes "security.*" xattrs (ACLs of the
#  SYSVOL share), which needs CAP_SYS_ADMIN. Start the container with
#  `docker run --cap-add SYS_ADMIN ...`, otherwise the provisioning fails with
#  "set_nt_acl ... NT_STATUS_ACCESS_DENIED".
# =============================================================================

set -euo pipefail

# -----------------------------------------------------------------------------
# Settings (can be overridden with environment variables)
# -----------------------------------------------------------------------------
REALM="${AD_REALM:-EDUSYNC.LOCAL}"
# The second test domain is provisioned in its own container.
if [ "${PROVISION_ANNEXE:-0}" = "1" ]; then
    REALM="ANNEXE.LOCAL"
fi
DOMAINE="${AD_DOMAIN:-${REALM%%.*}}"          # EDUSYNC.LOCAL -> EDUSYNC
MDP_ADMIN="${AD_ADMIN_PASSWORD:-TestPass123}"
REALM_MIN="${REALM,,}"                        # edusync.local (for mail addresses)
BASE_DN="DC=${REALM//./,DC=}"                 # DC=EDUSYNC,DC=LOCAL

SAMB_ADLIB="/var/lib/samba"                   # Samba data directory
SAMDB="$SAMB_ADLIB/private/sam.ldb"
TLS_DIR="$SAMB_ADLIB/private/tls"
SMB_CONF="/etc/samba/smb.conf"
KRBTMP="/etc/krb5.conf"
RESOLV_CONF="/etc/resolv.conf"
CA_SYSTEME="/usr/local/share/ca-certificates/edusync-ad.crt"
# State markers: only written when the step really succeeded.
MARQUEUR_PROVISION="$SAMB_ADLIB/.edusync_provision_ok"
MARQUEUR_SEMIS="$SAMB_ADLIB/.edusync_semis_ok"

PORT_LDAP=389
PORT_LDAPS=636
HEURE_DEBUT=$(date +%s)

# -----------------------------------------------------------------------------
# Logging
# -----------------------------------------------------------------------------
log()  { printf '[provision-ad] %s\n' "$*"; }
avert() { printf '[provision-ad] [WARNING] %s\n' "$*" >&2; }
die()  { printf '[provision-ad] [ERROR] %s\n' "$*" >&2; exit 1; }

# -----------------------------------------------------------------------------
# Test data set (deterministic: never a random value)
# -----------------------------------------------------------------------------

# OU tree created under DC=...  ->  "OU name|description"
OUS=(
    "Eleves|Student accounts"
    "Personnels|Staff accounts (teachers, administration, IT)"
    "Groupes|Security groups: classes, departments, RBAC delegations"
    "Services|Service and machine accounts"
    "Archive|Archived accounts / departures (purge)"
)

# The 5 class groups (5 students per class -> 25 students)
CLASSES=(Classe_6e_A Classe_6e_B Classe_5e_A Classe_4e_A Classe_3e_A)

# Students: sAMAccountName|First name|Last name  (25: eleve01 .. eleve25)
ELEVES=(
    "eleve01|Léa|Martin"
    "eleve02|Çagla|Durand"
    "eleve03|François|Lefebvre"
    "eleve04|Maëlys|Girard"
    "eleve05|Théo|Moreau"
    "eleve06|Camille|Bernard"
    "eleve07|Enzo|Roux"
    "eleve08|Jade|Fontaine"
    "eleve09|Nathan|Mercier"
    "eleve10|Chloé|Petit"
    "eleve11|Lucas|Garnier"
    "eleve12|Manon|Faure"
    "eleve13|Hugo|Blanc"
    "eleve14|Inès|Chevalier"
    "eleve15|Jules|Robin"
    "eleve16|Zoé|Marchand"
    "eleve17|Sacha|Dupont"
    "eleve18|Adèle|Meyer"
    "eleve19|Antoine|Guérin"
    "eleve20|Anaïs|Perrin"
    "eleve21|Gabriel|Aubert"
    "eleve22|Louna|Berger"
    "eleve23|Rayan|Guillaume"
    "eleve24|Éloïse|Barthélémy"
    "eleve25|Mathis|Caron"
)

# Staff: sAMAccountName|First name|Last name|Department|Classes taught (CSV, empty if n/a)
#   perso01-12 -> Enseignants | perso13-18,23,24 -> Administration | perso19-22,25 -> IT
PERSONNELS=(
    "perso01|Marie|Courtois|Enseignants|Classe_6e_A,Classe_6e_B"
    "perso02|Philippe|Renard|Enseignants|Classe_5e_A,Classe_4e_A"
    "perso03|Isabelle|Lemoine|Enseignants|Classe_3e_A,Classe_6e_A"
    "perso04|Julien|Perrot|Enseignants|Classe_6e_B,Classe_5e_A"
    "perso05|Sandrine|Aubry|Enseignants|Classe_4e_A,Classe_3e_A"
    "perso06|Olivier|Meunier|Enseignants|Classe_6e_A,Classe_4e_A"
    "perso07|Céline|Rolland|Enseignants|Classe_6e_B,Classe_3e_A"
    "perso08|Karim|Haddad|Enseignants|Classe_5e_A,Classe_6e_B"
    "perso09|Aurélie|Bonnet|Enseignants|Classe_4e_A,Classe_6e_A"
    "perso10|Vincent|Marchal|Enseignants|Classe_3e_A,Classe_5e_A"
    "perso11|Élodie|Prévost|Enseignants|Classe_6e_A,Classe_5e_A"
    "perso12|Damien|Leclercq|Enseignants|Classe_6e_B,Classe_4e_A"
    "perso13|Nathalie|Benali|Administration|"
    "perso14|Bruno|Vasseur|Administration|"
    "perso15|Sophie|Delaunay|Administration|"
    "perso16|Karine|Nguyen|Administration|"
    "perso17|Yann|Delacroix|Administration|"
    "perso18|Mireille|Fabre|Administration|"
    "perso19|Éric|Chaput|IT|"
    "perso20|Romain|Giraud|IT|"
    "perso21|Fatou|Diallo|IT|"
    "perso22|Ludovic|Sanchez|IT|"
    "perso23|Hélène|Robert|Administration|"
    "perso24|Patrick|Chevallier|Administration|"
    "perso25|Nicolas|Bonhomme|IT|"
)

# Department groups: name|description
SERVICES=(
    "Enseignants|All teachers (subjects and classes)"
    "Administration|Secretariat, school office and management"
    "IT|IT department and technical administration"
)

# RBAC delegation groups (permission scopes of the application)
RBAC=(
    "RBAC_Direction_Tous|Global delegation: all OUs (management)"
    "RBAC_Scolarite_Eleves|School office delegation: OU Eleves and classes"
    "RBAC_RH_Personnels|HR delegation: OU Personnels"
    "RBAC_IT_Services|Technical delegation: OU Services and Groupes"
    "RBAC_Lecture_Archive|Read-only delegation: OU Archive"
)

# RBAC group memberships: group|members (sAMAccountName or group)
RBAC_MEMBRES=(
    "RBAC_Direction_Tous|perso23,perso24,RBAC_Scolarite_Eleves,RBAC_RH_Personnels"
    "RBAC_Scolarite_Eleves|perso13,perso14,perso15"
    "RBAC_RH_Personnels|perso16,perso17"
    "RBAC_IT_Services|perso19,perso20,perso21,perso22,perso25"
    "RBAC_Lecture_Archive|perso18"
)

# Test GPO and fine-grained password policies
GPO_NOM="EduSync - Baseline test"
PSO_ELEVES="PSO_Eleves_Standard"
PSO_PERSONNELS="PSO_Personnels_Standard"

# -----------------------------------------------------------------------------
# Helpers
# -----------------------------------------------------------------------------

# Returns 0 if the given TCP port accepts a connection on localhost.
port_ouvert() {
    (exec 3<>/dev/tcp/127.0.0.1/"$1") 2>/dev/null
}

# Waits for a TCP port to open (delay in seconds, default 120 s).
attendre_port() {
    local port="$1" delai="${2:-120}" i
    for ((i = 1; i <= delai; i++)); do
        if port_ouvert "$port"; then
            return 0
        fi
        sleep 1
    done
    return 1
}

# Makes sure the container host name can be resolved (Samba needs it).
verifier_hostname() {
    local h ip
    h="$(hostname)"
    if ! getent hosts "$h" >/dev/null 2>&1; then
        ip="$(hostname -i 2>/dev/null | awk '{print $1}' || true)"
        if [ -n "$ip" ]; then
            log "Adding '$h' ($ip) to /etc/hosts (Samba must resolve it)"
            printf '%s %s\n' "$ip" "$h" >> /etc/hosts
        fi
    fi
}

# Writes /etc/krb5.conf for the current domain (idempotent).
ecrire_krb5_conf() {
    log "Writing $KRBTMP (realm $REALM)"
    cat > "$KRBTMP" <<EOF
# Generated by provision-ad.sh — test domain $REALM
[libdefaults]
    default_realm = $REALM
    dns_lookup_realm = false
    dns_lookup_kdc = true
    ticket_lifetime = 24h
    renew_lifetime = 7d
    forwardable = true
    rdns = false
    default_ccache_name = FILE:/tmp/krb5cc_%{uid}

[domain_realm]
    .$REALM_MIN = $REALM
    $REALM_MIN = $REALM
EOF
}

# Inserts lines right after "[global]" in smb.conf.
# Only used if the setting does not exist yet (idempotent).
inserer_apres_global() {
    local bloc="$SMB_CONF.bloc.$$" tmp="$SMB_CONF.tmp.$$"
    printf '%s\n' "$@" > "$bloc"
    awk -v bloc="$bloc" '
        /^\[global\]$/ && !insere { while ((getline l < bloc) > 0) print l; insere = 1 }
        { print }
    ' "$SMB_CONF" > "$tmp"
    mv "$tmp" "$SMB_CONF"
    rm -f "$bloc"
}

# Provisions the AD domain (first start only).
provisionner_domaine() {
    # The smb.conf shipped by the Debian package ("standalone server") prevents
    # samba-tool from provisioning: remove it so that Samba generates it again.
    rm -f "$SMB_CONF"
    log "Provisioning domain $REALM (NetBIOS domain $DOMAINE, server $(hostname)) ..."
    samba-tool domain provision \
        --realm="$REALM" \
        --domain="$DOMAINE" \
        --server-role=dc \
        --function-level=2008_R2 \
        --dns-backend=SAMBA_INTERNAL \
        --adminpass="$MDP_ADMIN" \
        --use-rfc2307 >/dev/null
    touch "$MARQUEUR_PROVISION"
    log "Domain $REALM provisioned (Administrator / $MDP_ADMIN)"
}

# Cleans up an unfinished provisioning (crash during the previous start).
nettoier_provision_incomplet() {
    avert "Incomplete provisioning found: cleaning up the partial state"
    rm -rf "$SAMB_ADLIB/private" "$SAMB_ADLIB/sysvol" "$SAMB_ADLIB/netlogon" \
           "$SAMB_ADLIB/lock" "$SAMB_ADLIB/cache"
    rm -f "$SMB_CONF" "$MARQUEUR_PROVISION" "$MARQUEUR_SEMIS"
}

# --- Step 2 : OU tree ----------------------------------------------
creer_ous() {
    local ligne nom desc
    log "Creating the OU tree under $BASE_DN"
    for ligne in "${OUS[@]}"; do
        IFS='|' read -r nom desc <<< "$ligne"
        if samba-tool ou list 2>/dev/null | grep -qx "OU=$nom"; then
            log "  OU=[$nom] already there"
        else
            samba-tool ou create "OU=$nom" --description="$desc" >/dev/null
            log "  OU=[$nom] created"
        fi
    done
}

# --- Step 3 : groups (classes, departments, RBAC delegations) ----------------
creer_groupes() {
    local classe svc nom desc
    log "Creating the test groups in OU=Groupes"
    for classe in "${CLASSES[@]}"; do
        _creer_groupe "$classe" "Test class ($classe)"
    done
    for ligne in "${SERVICES[@]}"; do
        IFS='|' read -r nom desc <<< "$ligne"
        _creer_groupe "$nom" "$desc"
    done
    for ligne in "${RBAC[@]}"; do
        IFS='|' read -r nom desc <<< "$ligne"
        _creer_groupe "$nom" "$desc"
    done
}

_creer_groupe() {
    local nom="$1" desc="$2"
    if samba-tool group list 2>/dev/null | grep -qx "$nom"; then
        log "  Group [$nom] already there"
    else
        samba-tool group add "$nom" --groupou="OU=Groupes" \
            --group-scope=Global --group-type=Security \
            --description="$desc" >/dev/null
        log "  Group [$nom] created"
    fi
}

# --- Step 4 : test accounts ----------------------------------------------
creer_comptes() {
    local existe i ligne id prenom nom ou classe classe_txt service
    # A single call: the list of existing accounts is the deduplication index.
    existe="$(samba-tool user list 2>/dev/null || true)"
    log "Creating the 25 student accounts (eleve01..eleve25)"

    i=0
    for ligne in "${ELEVES[@]}"; do
        IFS='|' read -r id prenom nom <<< "$ligne"
        classe="${CLASSES[$((i % ${#CLASSES[@]}))]}"
        if grep -qx "$id" <<< "$existe"; then
            log "  Account [$id] already there"
        else
            samba-tool user create "$id" "$MDP_ADMIN" \
                --use-username-as-cn \
                --userou="OU=Eleves" \
                --given-name="$prenom" --surname="$nom" \
                --mail-address="$id@$REALM_MIN" \
                --description="Test student - $classe" >/dev/null
            log "  Account [CN=$id,OU=Eleves,$BASE_DN] created ($prenom $nom)"
        fi
        i=$((i + 1))
    done

    log "Creating the 25 staff accounts (perso01..perso25)"
    for ligne in "${PERSONNELS[@]}"; do
        IFS='|' read -r id prenom nom service classe_txt <<< "$ligne"
        if grep -qx "$id" <<< "$existe"; then
            log "  Account [$id] already there"
        else
            samba-tool user create "$id" "$MDP_ADMIN" \
                --use-username-as-cn \
                --userou="OU=Personnels" \
                --given-name="$prenom" --surname="$nom" \
                --mail-address="$id@$REALM_MIN" \
                --department="$service" \
                --description="Test staff - department $service" >/dev/null
            log "  Account [CN=$id,OU=Personnels,$BASE_DN] created ($prenom $nom)"
        fi
    done
}

# --- Step 5 : memberships (students -> classes, staff -> departments) --------
gerer_adhesions() {
    local -A voulus=()                      # group -> CSV list of members
    local ligne id service classe_txt g membre manquants existants i

    # Students: each student joins a class (deterministic, by index).
    i=0
    for ligne in "${ELEVES[@]}"; do
        id="${ligne%%|*}"
        classe_txt="${CLASSES[$((i % ${#CLASSES[@]}))]}"
        voulus["$classe_txt"]="${voulus[$classe_txt]:+${voulus[$classe_txt]},}$id"
        i=$((i + 1))
    done

    # Staff: department + classes taught.
    for ligne in "${PERSONNELS[@]}"; do
        IFS='|' read -r id _ _ service classe_txt <<< "$ligne"
        voulus["$service"]="${voulus[$service]:+${voulus[$service]},}$id"
        if [ -n "$classe_txt" ]; then
            IFS=',' read -ra liste_classes <<< "$classe_txt"
            for classe_txt in "${liste_classes[@]}"; do
                voulus["$classe_txt"]="${voulus[$classe_txt]:+${voulus[$classe_txt]},}$id"
            done
        fi
    done

    # RBAC delegations (fixed members, nested groups included).
    for ligne in "${RBAC_MEMBRES[@]}"; do
        g="${ligne%%|*}"
        voulus["$g"]="${ligne#*|}"
    done

    log "Computing the group memberships"
    for g in "${!voulus[@]}"; do
        existants="$(samba-tool group listmembers "$g" 2>/dev/null || true)"
        manquants=""
        IFS=',' read -ra liste <<< "${voulus[$g]}"
        for membre in "${liste[@]}"; do
            if [ -z "$membre" ]; then
                continue
            fi
            if ! grep -qx "$membre" <<< "$existants"; then
                manquants="${manquants:+$manquants,}$membre"
            fi
        done
        if [ -n "$manquants" ]; then
            samba-tool group addmembers "$g" "$manquants" >/dev/null
            log "  [$g] += $manquants"
        fi
    done
}

# --- Step 5b: domain password policy ----------------
# The default "Windows Server" values are kept (complexity, history,
# minimum age, lockout disabled) but expiry is disabled: a test container
# stays in cache for days or weeks, and an expired password would make the
# tests fail. The PSOs do impose real lifetimes
# (90 days for students, 180 days for staff).
ajuster_politique_domaine() {
    local age_max
    age_max="$(samba-tool domain passwordsettings show 2>/dev/null \
               | awk -F': ' '/Maximum password age/{print $2}')"
    if [ "$age_max" = "0" ]; then
        log "Domain policy: password expiry already disabled"
        return 0
    fi
    if samba-tool domain passwordsettings set --max-pwd-age=0 >/dev/null 2>&1; then
        log "Domain policy: expiry disabled (${age_max:-?} d -> 0 d, PSOs unchanged)"
    else
        avert "Could not set the password policy (not blocking)"
    fi
}

# --- Step 6 : LDAPS (self-signed certificate + smb.conf) ----------------------
configurer_ldaps() {
    local ip courant
    ip="$(hostname -i 2>/dev/null | awk '{print $1}' || true)"

    if [ ! -s "$TLS_DIR/cert.pem" ] || [ ! -s "$TLS_DIR/key.pem" ]; then
        log "Generating the self-signed LDAPS certificate (10 years, RSA 2048)"
        mkdir -p "$TLS_DIR"
        openssl req -newkey rsa:2048 -nodes \
            -keyout "$TLS_DIR/key.pem" \
            -x509 -days 3650 -out "$TLS_DIR/cert.pem" \
            -subj "/C=FR/O=EduSync-AD/OU=Test AD/CN=$(hostname)" \
            -addext "subjectAltName=DNS:$(hostname),DNS:localhost,DNS:edusync-dc,DNS:$REALM,DNS:$REALM_MIN,IP:127.0.0.1,IP:$ip" \
            >/dev/null 2>&1
        # The self-signed CA is the certificate itself (the tests trust it).
        cp "$TLS_DIR/cert.pem" "$TLS_DIR/ca.pem"
        chmod 600 "$TLS_DIR/key.pem"
        log "  Written: $TLS_DIR/{cert.pem,key.pem,ca.pem}"
    else
        log "TLS certificate already there: $TLS_DIR/cert.pem"
    fi

    # Register the CA in the system store of the container: the tools
    # (ldapsearch -H ldaps://..., openssl) then trust the certificate without
    # having to disable the verification. Outside clients must import this
    # same file (see docs/AD_TEST_ENV.md).
    if [ ! -f "$CA_SYSTEME" ]; then
        cp "$TLS_DIR/ca.pem" "$CA_SYSTEME"
        update-ca-certificates >/dev/null 2>&1 || true
        log "Self-signed CA added to the system store of the container ($CA_SYSTEME)"
    fi

    # The smb.conf generated by the provisioning has no TLS setting.
    if grep -qE '^[[:space:]]*tls enabled[[:space:]]*=' "$SMB_CONF"; then
        log "TLS settings already in smb.conf"
    else
        inserer_apres_global \
            "	tls enabled = yes" \
            "	tls keyfile = $TLS_DIR/key.pem" \
            "	tls certfile = $TLS_DIR/cert.pem" \
            "	tls cafile = $TLS_DIR/ca.pem"
        log "LDAPS enabled: port 636 (tls enabled = yes)"
    fi

    # By default Samba requires a "strong" LDAP bind (TLS or SASL): any
    # clear-text simple bind on 389 is rejected (error 8). Windows Server
    # accepts a clear-text simple bind ("LDAP server signing = None"),
    # and the tests must be able to check the unencrypted LDAP 389 fallback.
    if grep -qE '^[[:space:]]*ldap server require strong auth[[:space:]]*=' "$SMB_CONF"; then
        sed -i "s|^[[:space:]]*ldap server require strong auth[[:space:]]*=.*|\tldap server require strong auth = no|" "$SMB_CONF"
        log "Clear-text LDAP simple bind allowed (ldap server require strong auth = no)"
    else
        inserer_apres_global "	ldap server require strong auth = no"
        log "Clear-text LDAP simple bind allowed (ldap server require strong auth = no)"
    fi

    # DNS forwarder: kept as written by the provisioning unless forced.
    if [ -n "${DNS_FORWARDER:-}" ]; then
        if grep -qE '^[[:space:]]*dns forwarder[[:space:]]*=' "$SMB_CONF"; then
            courant="$(grep -E '^[[:space:]]*dns forwarder[[:space:]]*=' "$SMB_CONF" | head -1)"
            sed -i "s|^[[:space:]]*dns forwarder[[:space:]]*=.*|\tdns forwarder = ${DNS_FORWARDER}|" "$SMB_CONF"
            log "dns forwarder: ${courant#*= } -> $DNS_FORWARDER"
        else
            inserer_apres_global "	dns forwarder = $DNS_FORWARDER"
            log "dns forwarder = $DNS_FORWARDER"
        fi
    fi
}

# --- Step 7 : start of Samba AD DC --------------------------------------
SAMBA_PID=""

arreter_samba() {
    if [ -n "$SAMBA_PID" ]; then
        log "Stopping Samba (signal received)"
        kill -TERM "$SAMBA_PID" 2>/dev/null || true
    fi
}
trap 'arreter_samba' TERM INT

demarrer_samba() {
    if port_ouvert "$PORT_LDAP"; then
        log "Samba AD DC already running (port $PORT_LDAP open)"
        return 0
    fi
    log "Starting Samba AD DC (Samba log -> standard output)"
    # -F: stay in the foreground; --debug-stdout: logs visible with docker logs.
    samba -F --debug-stdout --no-process-group &
    SAMBA_PID=$!
    log "Samba PID: $SAMBA_PID"

    # Wait for the LDAP port: fail fast if Samba dies at startup
    # (port 53 already taken, invalid configuration, missing permissions...).
    local i
    for ((i = 1; i <= 120; i++)); do
        if ! kill -0 "$SAMBA_PID" 2>/dev/null; then
            die "Samba stopped at startup (see the log above)"
        fi
        if port_ouvert "$PORT_LDAP"; then
            break
        fi
        if [ "$i" -eq 120 ]; then
            die "Samba did not open LDAP port $PORT_LDAP (timeout 120 s)"
        fi
        sleep 1
    done
    log "LDAP answers on port $PORT_LDAP"

    if ! attendre_port "$PORT_LDAPS" 60; then
        die "LDAPS unavailable: port $PORT_LDAPS does not answer"
    fi
    log "LDAPS answers on port $PORT_LDAPS"
}

# --- Step 8 : local DNS resolution -----------------------------------------
# The Samba commands (DC discovery through SRV _ldap._tcp) and Kerberos need
# to resolve the zone of the domain, which only Samba serves.
# So /etc/resolv.conf points to the built-in DNS of the DC (like a
# Windows Server that references itself); the external forwarder was already
# written to smb.conf by the provisioning.
configurer_resolution_dns() {
    local ancien
    if ! port_ouvert 53; then
        avert "Domain DNS not listening (port 53): /etc/resolv.conf unchanged"
        return 0
    fi
    if grep -qE '^[[:space:]]*nameserver[[:space:]]+127\.0\.0\.1$' "$RESOLV_CONF"; then
        log "DNS resolution already local (127.0.0.1 = domain DNS)"
        return 0
    fi
    ancien="$(grep -E '^[[:space:]]*nameserver' "$RESOLV_CONF" | head -1 | awk '{print $2}')"
    cp -a "$RESOLV_CONF" "$RESOLV_CONF.edusync-bak" 2>/dev/null || true
    printf 'nameserver 127.0.0.1\nsearch %s\n' "$REALM_MIN" > "$RESOLV_CONF"
    log "DNS resolution: ${ancien:-unknown} -> 127.0.0.1 (Samba DNS, zone $REALM)"
}

# --- Step 9 : GPO and fine-grained password policies ----------------
# The "gpo" commands query the DC through CLDAP: they need the local DNS
# resolution (above) AND credentials (the anonymous bind gives no write
# permission on CN=Policies).
GPO_ETAT="missing"

creer_gpo_de_test() {
    local sortie guid
    if samba-tool gpo listall -U "Administrator%$MDP_ADMIN" 2>/dev/null | grep -qF "$GPO_NOM"; then
        GPO_ETAT="present"
        log "GPO [$GPO_NOM] already there"
        return 0
    fi
    if ! sortie="$(samba-tool gpo create "$GPO_NOM" -U "Administrator%$MDP_ADMIN" 2>&1)"; then
        avert "Could not create the test GPO (not blocking)"
        avert "  $(printf '%s' "$sortie" | grep -m1 -E '^(ERROR|LDAP)' || printf '%s' "$sortie" | tail -1)"
        GPO_ETAT="failed"
        return 0
    fi
    guid="$(printf '%s' "$sortie" | grep -oE '\{[0-9A-Fa-f-]{36}\}' | head -1)"
    GPO_ETAT="present"
    log "GPO created: [$GPO_NOM] $guid"
    # Link to OU Eleves (best effort): samba-tool gpo setlink expects the GUID.
    if [ -n "$guid" ] && samba-tool gpo setlink "OU=Eleves,$BASE_DN" "$guid" \
            -U "Administrator%$MDP_ADMIN" >/dev/null 2>&1; then
        log "  linked to OU=Eleves"
    else
        avert "GPO link -> OU=Eleves not applied (not blocking)"
    fi
}

creer_pso_de_test() {
    # Fine-grained policy 1: students (applied to the 5 class groups).
    if samba-tool domain passwordsettings pso list 2>/dev/null | grep -q "$PSO_ELEVES"; then
        log "PSO [$PSO_ELEVES] already there"
    else
        samba-tool domain passwordsettings pso create "$PSO_ELEVES" 10 \
            --min-pwd-length=8 --complexity=on --history-length=5 \
            --min-pwd-age=0 --max-pwd-age=90 \
            --account-lockout-threshold=5 --account-lockout-duration=10 \
            --reset-account-lockout-after=10 >/dev/null 2>&1 \
            || { avert "Could not create the student PSO (not blocking)"; return 0; }
        log "PSO created: [$PSO_ELEVES] (priority 10, 8 chars min, lockout 5)"
        local classe
        for classe in "${CLASSES[@]}"; do
            samba-tool domain passwordsettings pso apply "$PSO_ELEVES" "$classe" \
                >/dev/null 2>&1 || true
        done
        log "  applied to the groups: ${CLASSES[*]}"
    fi

    # Fine-grained policy 2: staff (applied to the 3 department groups).
    if samba-tool domain passwordsettings pso list 2>/dev/null | grep -q "$PSO_PERSONNELS"; then
        log "PSO [$PSO_PERSONNELS] already there"
    else
        samba-tool domain passwordsettings pso create "$PSO_PERSONNELS" 20 \
            --min-pwd-length=12 --complexity=on --history-length=12 \
            --min-pwd-age=1 --max-pwd-age=180 \
            --account-lockout-threshold=10 --account-lockout-duration=15 \
            --reset-account-lockout-after=30 >/dev/null 2>&1 \
            || { avert "Could not create the staff PSO (not blocking)"; return 0; }
        log "PSO created: [$PSO_PERSONNELS] (priority 20, 12 chars min)"
        local svc
        for svc in Enseignants Administration IT; do
            samba-tool domain passwordsettings pso apply "$PSO_PERSONNELS" "$svc" \
                >/dev/null 2>&1 || true
        done
        log "  applied to the groups: Enseignants Administration IT"
    fi
}

# --- Step 10 : summary ------------------------------------------------
afficher_resume() {
    local nb_eleves nb_persos nb_ous duree
    nb_eleves="$(samba-tool user list 2>/dev/null | grep -cE '^eleve[0-9]+$' || true)"
    nb_persos="$(samba-tool user list 2>/dev/null | grep -cE '^perso[0-9]+$' || true)"
    nb_ous="$(samba-tool ou list 2>/dev/null | grep -cE '^OU=(Eleves|Personnels|Groupes|Services|Archive)$' || true)"
    duree=$(( $(date +%s) - HEURE_DEBUT ))

    log "-----------------------------------------------------------"
    log "Domain ............. $REALM (NetBIOS $DOMAINE)"
    log "Base DN ............ $BASE_DN"
    log "Credentials ........ Administrator@$REALM / $MDP_ADMIN"
    log "LDAP / LDAPS ....... ports $PORT_LDAP / $PORT_LDAPS (self-signed certificate)"
    log "SMB / DNS / Kerberos  445 / 53 / 88"
    log "Test OUs ........... $nb_ous/5 (Eleves, Personnels, Groupes, Services, Archive)"
    log "Student accounts ... $nb_eleves/25 (CN=eleveNN,OU=Eleves,$BASE_DN)"
    log "Staff accounts ..... $nb_persos/25 (CN=persoNN,OU=Personnels,$BASE_DN)"
    log "Groups ............. ${#CLASSES[@]} classes + ${#SERVICES[@]} departments + ${#RBAC[@]} RBAC delegations"
    log "GPO / PSO .......... GPO [$GPO_NOM]: $GPO_ETAT | PSO [$PSO_ELEVES] + [$PSO_PERSONNELS]"
    log "Provisioning finished in ${duree}s"
    log "-----------------------------------------------------------"
}

# =============================================================================
# Main flow
# =============================================================================
verifier_hostname
ecrire_krb5_conf

# 1. AD domain ----------------------------------------------------------------
if [ -f "$MARQUEUR_PROVISION" ]; then
    log "Domain already provisioned: $REALM (skip)"
elif [ -f "$SAMDB" ]; then
    # sam.ldb there without the marker = interrupted provisioning.
    nettoier_provision_incomplet
    provisionner_domaine
else
    provisionner_domaine
fi

# 2. Test objects (OUs, groups, accounts, memberships) -------------------------
if [ -f "$MARQUEUR_SEMIS" ] && [ "${PROVISION_FORCE:-0}" != "1" ]; then
    log "Test objects already created: nothing to do (skip)"
else
    creer_ous
    creer_groupes
    creer_comptes
    gerer_adhesions
    ajuster_politique_domaine
    touch "$MARQUEUR_SEMIS"
    log "Test objects created (OUs, groups, 50 accounts, memberships)"
fi

# 3. LDAPS --------------------------------------------------------------------
configurer_ldaps

# 4. Samba AD DC --------------------------------------------------------------
demarrer_samba

# 5. Local resolution of the domain zone (DC discovery, Kerberos) -----
configurer_resolution_dns

# 6. GPO + fine-grained policies (after the start: LDAP access guaranteed) -------
creer_gpo_de_test
creer_pso_de_test

# 7. Summary then the final message (testcontainers waits for it) ----------
afficher_resume
printf 'Samba AD DC ready\n'

# The container stays alive as long as Samba runs (docker stop → SIGTERM → exit).
code_statut=0
if [ -n "$SAMBA_PID" ]; then
    set +e
    wait "$SAMBA_PID"
    code_statut=$?
    set -e
else
    # Samba is already supervised (script started again inside the container):
    # just keep the container alive.
    log "Samba supervised by another process: the container stays alive"
    while :; do
        sleep 5
    done
fi
log "Samba AD DC stopped (code $code_statut)"
exit "$code_statut"

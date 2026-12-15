# Set up a disposable WSL2 guest, bound only to its private virtual NIC.
set -eu
uname -a
/usr/sbin/sshd -V
ip -br link
dev=$(ip -4 route show default | awk 'NR==1{print $5}')
addr=$(ip -4 -o addr show dev "$dev" scope global | awk 'NR==1{print $4}' | cut -d/ -f1)
host=$(ip -4 route show default | awk 'NR==1{print $3}')
test -n "$dev" && test -n "$addr" && test -n "$host"
echo "$dev" > /root/dev
echo "$addr" > /root/addr
umask 077
useradd -m -s /bin/bash fsrepro
openssl rand -hex 24 > /root/pw
echo "fsrepro:$(cat /root/pw)" | chpasswd
mkdir -p /run/sshd
ssh-keygen -q -t ed25519 -N '' -f /root/hostkey
printf '%s ' "$addr" > /root/known_hosts
cat /root/hostkey.pub >> /root/known_hosts
cat >/root/sshd_config <<CONF
Port 22
ListenAddress $addr
HostKey /root/hostkey
PasswordAuthentication yes
AllowUsers fsrepro@$host
PermitRootLogin no
UsePAM yes
Subsystem sftp /usr/lib/openssh/sftp-server
LogLevel VERBOSE
CONF
/usr/sbin/sshd -t -f /root/sshd_config
head -c 524288000 /dev/urandom > /root/payload
tar -czf /home/fsrepro/test357.tar.gz -C /root payload
chown fsrepro:fsrepro /home/fsrepro/test357.tar.gz
sha256sum /home/fsrepro/test357.tar.gz | cut -d' ' -f1 > /root/hash
ip link show dev "$dev"
command -v tc || true
cat >/root/observe <<'SCRIPT'
#!/bin/bash
set -eu
case "$1" in
start)
    echo "$$" > /root/capid
    exec tcpdump --immediate-mode -i "$(cat /root/dev)" -nn -s 80 -B 8192 -Z root -w /root/headers.pcap 'tcp dst port 22 or (tcp src port 22 and (tcp[tcpflags] & 7 != 0))'
    ;;
stop)
    kill -INT "$(cat /root/capid)"
    ;;
show)
    python3 /root/headers.py /root/headers.pcap 22
    echo "First FIN/RST"
    tcpdump -nn -t -r /root/headers.pcap -c 2 'tcp[tcpflags] & 5 != 0'
    echo "Last data packets from Windows"
    tcpdump -nn -tt -r /root/headers.pcap 'tcp dst port 22' 2>/dev/null | grep -E 'length [1-9]' | tail -n 8
    ;;
esac
SCRIPT
# Stop before the trailing CRLF added by the PowerShell pipeline.
exit 0

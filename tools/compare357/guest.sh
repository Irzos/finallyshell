set -eu
mkdir -p /srv/test357
mv /home/fsrepro/test357.tar.gz /srv/test357/
chown fsrepro:fsrepro /srv/test357
usermod -d /srv/test357 fsrepro
chmod 644 /etc/ssh/test357.pub
echo 'AuthorizedKeysFile /etc/ssh/test357.pub' >>/root/sshd_config
sed -i 's/LogLevel VERBOSE/LogLevel DEBUG1/' /root/sshd_config
/usr/sbin/sshd -t -f /root/sshd_config
stat -c '%s' /srv/test357/test357.tar.gz > /root/size
cat >/root/stop-test-session <<'SCRIPT'
set -eu
# This WSL2 VM is created only for the trial and has a single test user.
pids=$(pgrep -u fsrepro -x sshd-session)
test "$(echo "$pids" | wc -l)" = 1
kill -TERM "$pids"
SCRIPT
tc qdisc replace dev "$(cat /root/dev)" root netem delay 1ms 0.2ms rate 950mbit limit 8000
tc qdisc show dev "$(cat /root/dev)"
exit 0

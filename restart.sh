#!/bin/bash
set -e

cd "$(dirname "$0")"
export PATH=$PATH:/usr/local/go/bin

echo "go build"
go mod tidy
go build -o later_ctl main.go
chmod +x ./later_ctl

CONFIG_FILE="${CONFIG_FILE:-dev.yml}"
if [ ! -f "$CONFIG_FILE" ] && [ -f config.yml ]; then
  cp config.yml "$CONFIG_FILE"
fi

mkdir -p logs

# 已安装 systemd 守护（/etc/systemd/system/laterctl.service）时交由 systemd 重启
if [ -f /etc/systemd/system/laterctl.service ] && command -v systemctl >/dev/null 2>&1; then
  echo "restart later_ctl via systemd"
  if [ "$(id -u)" = "0" ]; then
    systemctl restart laterctl
    systemctl is-active laterctl || true
  else
    sudo systemctl restart laterctl
    sudo systemctl is-active laterctl || true
  fi
  echo "run later_ctl success"
  sleep 1
  ps -ef | grep "[l]ater_ctl"
  exit 0
fi

echo "kill later_ctl service"
killall later_ctl 2>/dev/null || true
# 兼容旧版本进程名
killall go_service 2>/dev/null || true
sleep 1

filename="./logs/output.log"
nohup ./later_ctl -c "$CONFIG_FILE" >> "$filename" 2>&1 &
echo "run later_ctl success"
sleep 1
ps -ef | grep "[l]ater_ctl"

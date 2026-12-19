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

echo "kill later_ctl service"
killall later_ctl 2>/dev/null || true
# 兼容旧版本进程名
killall go_service 2>/dev/null || true
sleep 1

mkdir -p logs
filename="./logs/output.log"
nohup ./later_ctl -c "$CONFIG_FILE" >> "$filename" 2>&1 &
echo "run later_ctl success"
sleep 1
ps -ef | grep "[l]ater_ctl"

#!/bin/sh
# Creates the broker's password file from the environment, then starts it.
set -eu
mosquitto_passwd -b -c /run/mosquitto-passwd watt-api "$WATT_MQTT_API_PASSWORD"
mosquitto_passwd -b /run/mosquitto-passwd watt-edge "$WATT_MQTT_EDGE_PASSWORD"
# Copied so the owner and mode can be right whatever the host's file system is.
cp /etc/watt/acl /run/mosquitto-acl
chown mosquitto:mosquitto /run/mosquitto-passwd /run/mosquitto-acl /mosquitto/data
chmod 600 /run/mosquitto-passwd /run/mosquitto-acl
exec mosquitto -c /etc/watt/mosquitto.prod.conf

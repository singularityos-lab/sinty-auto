#!/bin/sh
set -e
cd "$(dirname "$0")/.."
gomobile bind -target=android/arm64,android/arm,android/amd64 -androidapi 26 \
    -javapkg dev.sinty.car.core -o android/app/libs/sintycar.aar ./mobile/car

.PHONY: test build clean

# テスト(AWSには接続しない)
test:
	go vet ./...
	go test -race ./...

# Lambda用の実行ファイルを作る。ファイル名は bootstrap でなければならない
build:
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -tags lambda.norpc -ldflags="-s -w" -o dist/bootstrap ./cmd/lambda

clean:
	rm -rf dist

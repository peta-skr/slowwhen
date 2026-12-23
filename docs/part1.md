# part1: 未接続のEBSを見つける

## できること

1つのリージョンを調べて、どのEC2にもつながっていないEBSを表示します。

```
未接続のEBS(ap-northeast-1): 1件
- vol-0123456789abcdef0 "old-db" gp3 100GiB 作成から120日
```

EC2を削除しても、設定によってはEBSだけが残り、料金がかかり続けます。これを見つけるのが最初の目標です。

## 読む順番

1. `internal/scan/ebs.go`: EBSを探す本体
2. `internal/scan/ebs_test.go`: AWSなしで動きを確かめるテスト
3. `cmd/slowwhen/main.go`: 1の `UnattachedVolumes` を呼び出して、結果を表示する入口

## 押さえておきたいこと

**未接続かどうかは `status` で分かる。**
使用中のEBSは `in-use`、つながっていないものは `available` です。絞り込みはAWS側に任せています。

**一覧は何ページかに分かれて返ってくる。**
1ページ目だけを読むと、数が多いときに見落とします。`Paginator` を使うと最後まで読めます。

**本物のAWSがなくてもテストできる。**
`UnattachedVolumes` は `*ec2.Client` ではなくインターフェースを受け取ります。
テストでは、決めた答えを返す偽物(`fakeVolumes`)を渡しています。このやり方は、以降のpartでも同じです。

## 試してみる

- `ebs.go` の `Filters` を消して `go test ./...` を実行すると、どのテストが落ちるか
- `for pages.HasMorePages()` を `if` に変えると、どうなるか

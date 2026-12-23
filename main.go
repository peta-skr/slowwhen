// Command slowwhen は、PostgreSQLのSELECT文を値ごとに実行し、比較元と比較先の時間を並べる。
package main

import (
	"context"
	"fmt"
	"io"
	"os"
)

func main() { os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr)) }

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fmt.Fprintln(stderr, "まだ作っていません")
	return 2
}

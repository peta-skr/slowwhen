// Package pg は、PostgreSQLでSELECT文を読み取り専用・時間制限つきで実行する。
package pg

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"

	"github.com/peta-skr/slowwhen/internal/plan"
)

// ErrTimeout は、時間切れでSQLを打ち切ったことを表す。
var ErrTimeout = errors.New("時間切れで打ち切りました")

// FatalError は、ほかの値を試しても無駄なエラー。接続断や書き込みの検出など。
type FatalError struct{ Err error }

func (e *FatalError) Error() string { return e.Err.Error() }
func (e *FatalError) Unwrap() error { return e.Err }

// replyGrace は、statement_timeoutのあともサーバーの返事を待つ時間。
// これを過ぎたら通信が途切れたとみなす。
const replyGrace = 10 * time.Second

// Client は1本の接続。同時に使えるのは1つのゴルーチンだけ。
type Client struct {
	conn    *pgconn.PgConn
	timeout time.Duration
}

// otherURL は、postgresql+psycopg:// のように、ほかの道具だけが読めるURLかを返す。
// pgconnは key=value 形式とみなし、パスワードを含む文字列を設定の名前としてサーバーへ送ってしまう。
func otherURL(connString string) bool {
	scheme, _, ok := strings.Cut(connString, "://")
	return ok && !strings.ContainsAny(scheme, " =") && scheme != "postgres" && scheme != "postgresql"
}

// Connect は接続する。connString にはURLか key=value 形式を渡す。
// パスワードはPGPASSWORDや~/.pgpassからも読まれる。
func Connect(ctx context.Context, connString string, timeout time.Duration) (*Client, error) {
	connString = strings.TrimSpace(connString)
	cfg, err := pgconn.ParseConfig(connString)
	// エラーの文や誤って読まれたホスト名には、パスワードが混ざることがある。そのまま表示しない。
	var pathErr *fs.PathError
	switch {
	case errors.As(err, &pathErr): // 証明書などのファイルを読めない
		return nil, fmt.Errorf("接続先の設定を読めません: %w", pathErr)
	case err != nil || strings.Contains(cfg.Host+cfg.Database, "@") || otherURL(connString):
		return nil, errors.New("接続先を読めません。postgres://ユーザー@ホスト/DB名 か key=value の形で指定してください。" +
			"URLの中のパスワードの記号は、@ を %40 のように書き換えてください")
	}
	cfg.RuntimeParams["client_encoding"] = "UTF8"
	cfg.RuntimeParams["application_name"] = "slowwhen"
	if cfg.ConnectTimeout == 0 {
		cfg.ConnectTimeout = 10 * time.Second
	}
	// Ctrl-Cなどで中断したとき、接続を切るだけだとSQLがサーバーで動き続ける。取り消しも送る。
	cfg.BuildContextWatcherHandler = func(c *pgconn.PgConn) ctxwatch.Handler {
		return &pgconn.CancelRequestContextWatcherHandler{Conn: c, DeadlineDelay: 3 * time.Second}
	}
	conn, err := pgconn.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &Client{conn: conn, timeout: timeout}, nil
}

// Close は接続を閉じる。
func (c *Client) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c.conn.Close(ctx)
}

// Query は、1本の接続で実行する1つのSELECT文。
type Query struct {
	Client *Client
	SQL    string
}

// Run は結果を最後まで読み捨て、かかった時間と行数を返す。
// 時間切れなら ErrTimeout を返す。
func (q *Query) Run(ctx context.Context, args [][]byte) (elapsed time.Duration, rows int64, err error) {
	err = q.Client.readOnly(ctx, func(ctx context.Context) error {
		start := time.Now()
		r := q.Client.conn.ExecParams(ctx, q.SQL, args, nil, nil, nil)
		for r.NextRow() {
			rows++
		}
		_, err := r.Close()
		elapsed = time.Since(start)
		return err
	})
	return elapsed, rows, err
}

// Explain は実行計画を返す。analyze なら実際に実行し、行数の実測も含める。
func (q *Query) Explain(ctx context.Context, args [][]byte, analyze bool) (*plan.Node, error) {
	// 必要なのは行数だけなので、時刻の取得(TIMING)は止めて負荷を減らす。
	options := "VERBOSE, FORMAT JSON"
	if analyze {
		options += ", ANALYZE, TIMING OFF"
	}
	var out []byte
	err := q.Client.readOnly(ctx, func(ctx context.Context) error {
		r := q.Client.conn.ExecParams(ctx, "EXPLAIN ("+options+") "+q.SQL, args, nil, nil, nil).Read()
		if r.Err == nil {
			out = r.Rows[0][0]
		}
		return r.Err
	})
	if err != nil {
		return nil, err
	}
	return plan.Parse(out)
}

// Check は、実行せずに計画だけを作り、SQLが使えることと書き込まないことを確かめる。
func (q *Query) Check(ctx context.Context, args [][]byte) error {
	root, err := q.Explain(ctx, args, false)
	var pgErr *pgconn.PgError
	var fatal *FatalError
	if errors.As(err, &pgErr) && !errors.As(err, &fatal) {
		switch pgErr.Code[:2] {
		case "08", "42": // パラメータの数の間違い、構文や名前の間違い
			// ただし、存在しない表の名前を値に渡したときなども42になる。値をNULLにしても出るならSQLの間違い
			if _, nullErr := q.Explain(ctx, make([][]byte, len(args)), false); nullErr != nil {
				return err
			}
		}
		return nil // 値しだいのエラー。計測のときに値ごとに報告する
	}
	if err != nil {
		return err
	}
	if root.Writes() {
		return errors.New("SELECT文だけを受け付けます(書き込みや行ロックを含んでいます)")
	}
	return nil
}

// readOnly は、読み取り専用トランザクションの中で f を実行し、必ずロールバックする。
func (c *Client) readOnly(ctx context.Context, f func(context.Context) error) error {
	ctx, cancel := context.WithTimeoutCause(ctx, c.timeout+replyGrace, errors.New("サーバーから返事がありません"))
	defer cancel()

	// 設定はSET LOCALなので、このトランザクションだけに効く。
	// 値ごとの計画を必ず見るため、汎用計画への切り替えは止める。
	begin := fmt.Sprintf(`BEGIN READ ONLY;
		SET LOCAL statement_timeout = %d;
		SET LOCAL plan_cache_mode = force_custom_plan`, c.timeout.Milliseconds())
	if _, err := c.conn.Exec(ctx, begin).ReadAll(); err != nil {
		return &FatalError{fmt.Errorf("読み取り専用トランザクションを開始できません: %w", err)}
	}
	start := time.Now()
	err := f(ctx)
	elapsed := time.Since(start)
	if ctx.Err() != nil {
		return &FatalError{context.Cause(ctx)}
	}
	// アドバイザリロックはロールバックしても残り、もう一方の接続を待たせてしまう。
	if _, rbErr := c.conn.Exec(ctx, "ROLLBACK; SELECT pg_advisory_unlock_all()").ReadAll(); rbErr != nil {
		return &FatalError{errors.Join(err, rbErr)}
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch {
		case pgErr.Code == "57014" && elapsed >= c.timeout: // query_canceled
			return ErrTimeout
		case pgErr.Code == "25006": // read_only_sql_transaction
			return &FatalError{fmt.Errorf("SELECT文だけを受け付けます。読み取り専用では実行できないSQLです: %w", err)}
		}
	}
	return err
}

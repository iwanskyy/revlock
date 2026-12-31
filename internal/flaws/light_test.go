package flaws

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Each case is written here for the test. A line with BAD must be found, and nothing else.
func TestLight(t *testing.T) {
	for name, src := range map[string]string{
		"app/a.rb": `class A < B
  def index
    @a = User.where("name = '#{params[:q]}'") # BAD sql
    @b = User.where("name = ?", params[:q])
    @c = User.where(name: params[:q])
    id = params[:id].to_i
    @d = User.where("id = #{id}")
    dir = params[:dir]
    system("tar x #{dir}") # BAD cmd
    system("tar", "x", dir)
    x = "echo #{dir}"
    out = ` + "`#{x}`" + ` # BAD cmd
    redirect_to params[:next] # BAD redirect
    redirect_to root_path
    data = Marshal.load(cookies[:s]) # BAD object
    y = YAML.safe_load(params[:y])
    show(params[:file])
  end
  def show(f)
    File.read("/data/" + f) # BAD path
  end
  def fine
    sort = params[:sort]
    return unless ALLOWED.include?(sort)
    User.order("#{sort} asc")
    # system(params[:x])
  end
end`,
		"src/a.kt": `class A(val db: SQLiteDatabase) {
  @GetMapping("/a")
  fun a(@RequestParam name: String, @RequestParam n: String): String {
    db.rawQuery("select * from t where n = '$name'", null) // BAD sql
    db.rawQuery("select * from t where n = ?", arrayOf(name))
    val k = n.toInt()
    db.execSQL("delete from t where id = $k")
    Runtime.getRuntime().exec("ping ${name}") // BAD cmd
    load(name)
    return "ok"
  }
  fun load(p: String) = File("/srv/" + p) // BAD path
  val c = Cipher.getInstance("AES/ECB/PKCS5Padding") // BAD crypto
}`,
		"src/a.rs": `async fn a(Query(q): Query<Q>, State(db): State<Pool>) -> Html<String> {
    let sql = format!("select * from t where n = '{}'", q.name);
    sqlx::query(&sql).fetch_all(&db).await; // BAD sql
    sqlx::query("select * from t where n = $1").bind(&q.name).fetch_all(&db).await;
    let id = q.id.parse::<i32>().unwrap();
    db.execute(&format!("delete from t where id = {}", id));
    let c = Client::builder().danger_accept_invalid_certs(true).build(); // BAD tls
    std::fs::read_to_string(format!("/srv/{}", q.file)); // BAD path
    Html("fixed".to_string())
}`,
		"src/a.c": `#include <stdio.h>
void run(char *what) {
    char cmd[200];
    sprintf(cmd, "ls %s", what); // BAD overflow
    system(cmd); // BAD cmd
}
int main(int argc, char **argv) {
    char b[10];
    gets(b); // BAD overflow
    strcpy(b, argv[1]); // BAD overflow
    strcpy(b, "ok");
    printf(argv[1]); // BAD format
    printf("%s", argv[1]);
    int n = atoi(argv[2]);
    run(argv[1]);
    return 0;
}`,
		"src/a.swift": `func a(_ req: Request) throws -> Response {
    let name = req.query["name"]
    db.raw("select * from t where n = '\(name)'") // BAD sql
    let id = Int(req.query["id"])
    db.raw("select * from t where id = \(id)")
    return req.redirect(to: name) // BAD redirect
}`,
		"src/a.scala": `class A {
  def a(request: Request) = {
    val q = request.getQueryString("q")
    SQL(s"select * from t where n = '$q'") // BAD sql
    Redirect("/home")
  }
}`,
	} {
		var want, got []string
		for i, l := range strings.Split(src, "\n") {
			if _, k, ok := strings.Cut(l, "BAD "); ok {
				want = append(want, fmt.Sprintf("%d %s", i+1, k))
			}
		}
		for _, f := range Find([]File{{name, []byte(src)}}) {
			got = append(got, fmt.Sprintf("%d %s", f.Line, f.Kind))
			if f.Name == "" || f.CWE == 0 {
				t.Error("no words for", f.Kind)
			}
		}
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(want, got) {
			t.Errorf("%s\nwant %q\ngot  %q", name, want, got)
		}
	}
}

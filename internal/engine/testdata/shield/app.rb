# A program with holes on purpose, for the test of the shield. It listens on this computer only.
require "webrick"
require "stringio"
require "json"
require "uri"
require "net/http"
require "sqlite3"
require File.join(ENV["SHIELD"], "revlock_shield")

HERE = __dir__

app = lambda do |env|
  n = URI.decode_www_form(env["QUERY_STRING"].to_s).to_h["n"].to_s
  begin
    db = SQLite3::Database.new(":memory:")
    db.execute_batch("create table u(n text); insert into u values('ana')")
    o = case env["PATH_INFO"]
        when "/sql" then db.execute("select n from u where n='#{n}'").to_json
        when "/order" then db.execute("select n from u order by " + n).to_json
        when "/safe" then db.execute("select n from u where n=?", [n]).to_json
        when "/body" then db.execute("select n from u where n='#{JSON.parse(env['rack.input'].read)['n']}'").to_json
        when "/cmd" then `echo #{n}`
        when "/file" then File.read(File.join(HERE, "pub", n))
        when "/url" then Net::HTTP.get(URI(n)); "went"
        else "ok"
        end
    [200, {}, [o]]
  rescue RevlockShield::Stopped
    raise
  rescue StandardError => e
    [500, {}, [e.message]]
  end
end

shielded = RevlockShield.new(app)
server = WEBrick::HTTPServer.new(Port: 0, BindAddress: "127.0.0.1", Logger: WEBrick::Log.new(File::NULL), AccessLog: [])
server.mount_proc("/") do |req, res|
  env = { "REQUEST_METHOD" => req.request_method, "PATH_INFO" => req.path, "QUERY_STRING" => req.query_string.to_s,
          "CONTENT_TYPE" => req.content_type.to_s, "rack.input" => StringIO.new(req.body.to_s) }
  req.header.each { |k, v| env["HTTP_" + k.upcase.tr("-", "_")] = v.join(",") }
  status, _, body = shielded.call(env)
  res.status = status
  res.body = body.join
end
puts "up #{server.listeners[0].addr[1]}"
$stdout.flush
server.start

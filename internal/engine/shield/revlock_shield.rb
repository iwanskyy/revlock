# Revlock shield. Watches what a request does inside this program, and stops it when text from outside
# becomes part of a database question, a shell command, a file path or an inner address.
#
#   require_relative "revlock_shield"
#   use RevlockShield                          # config.ru
#   config.middleware.use RevlockShield        # Rails, in config/application.rb
#
# It starts by watching only. REVLOCK_SHIELD=block stops attacks, REVLOCK_SHIELD=off does nothing.
# With REVLOCK_DSN set, an attack is reported there: which kind and which route, never what was sent.
require "json"
require "net/http"
require "uri"

class RevlockShield
  class Stopped < RuntimeError
    def status
      403
    end
  end

  MODE = ENV["REVLOCK_SHIELD"] || "watch"
  MAX = 256 * 1024
  NAMES = { sql: "database question", cmd: "shell command", path: "file path", ssrf: "inner address" }.freeze
  WORD = /'(?:[^'\\]|\\.|'')*'?|"(?:[^"\\]|\\.|"")*"?|`[^`]*`?|--[^\n]*|\/\*.*?(?:\*\/|\z)|[A-Za-z_][\w$]*|\d[\w.]*|\s+|./m
  ORDER = /\A\s*[\w.]+(\s+(asc|desc))?(\s*,\s*[\w.]+(\s+(asc|desc))?)*\s*\z/i
  UP = /(\A|[\\\/])\.\.([\\\/]|\z)/
  DEEP = /\A(\/(etc|proc|root|home|Users|var|usr|bin|sys|dev|opt|private)\/|file:)/
  INNER = /\A(localhost|.*\.(internal|local|localhost)|0\.|10\.|127\.|169\.254\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7])\.|::1\z|::\z|::ffff:|f[cd][0-9a-f]{2}:|fe[89ab][0-9a-f]:)/i

  @told = {}

  # --- what came in ---
  def self.flat(v, out, depth = 0)
    case v
    when String then out[v] = true if v.length > 1 && out.size < 2000
    when Hash
      v.each { |k, x| out[k.to_s] = true if k.to_s.length > 1; flat(x, out, depth + 1) } if depth < 8
    when Array
      v.each { |x| flat(x, out, depth + 1) } if depth < 8
    end
  end

  def self.form(s, out)
    s.split("&").each do |p|
      _, v = p.split("=", 2)
      flat(URI.decode_www_form_component(v.to_s).scrub, out) if v
    end
  rescue ArgumentError
    nil
  end

  def self.inputs(env, body)
    out = {}
    form(env["QUERY_STRING"].to_s, out)
    path = env["PATH_INFO"].to_s
    whole = (URI.decode_www_form_component(path.gsub("+", "%2B")).scrub rescue path)
    whole.split("/").each { |s| flat(s, out) }
    flat(whole, out) if whole.include?("..")
    env.each do |k, v|
      next unless k.start_with?("HTTP_") && v.is_a?(String)
      if k == "HTTP_COOKIE"
        v.split(";").each { |c| flat((URI.decode_www_form_component(c.split("=", 2)[1].to_s.strip) rescue ""), out) }
      elsif k !~ /\AHTTP_(HOST|CONNECTION|ACCEPT|CONTENT|AUTHORIZATION|IF_|SEC_|UPGRADE)/
        flat(v, out)
      end
    end
    type = env["CONTENT_TYPE"].to_s
    if type.include?("json")
      begin
        flat(JSON.parse(body), out)
      rescue JSON::ParserError
        nil
      end
    elsif type.include?("urlencoded")
      form(body, out)
    elsif type.include?("multipart")
      body.scan(/\r\n\r\n(.*?)\r\n--/m) { |m| flat(m[0], out) }
    elsif !body.empty?
      flat(body, out)
    end
    out.keys
  end

  # --- what is an attack ---
  def self.places(text, v)
    at = text.index(v)
    n = 0
    while at && n < 20
      yield at
      at = text.index(v, at + 1)
      n += 1
    end
  end

  def self.sql?(sql, v)
    return false if v.length < 3 || (v =~ /\A[\w.@-]+\z/ && !v.include?("--")) || v =~ ORDER || v.strip == sql.strip
    places(sql, v) do |at|
      held = false
      pos = 0
      sql.scan(WORD) do
        word = Regexp.last_match(0)
        last = pos + word.length
        if at >= pos && at + v.length <= last
          held = word =~ /\A['"`\d]/ && (at > pos || word =~ /\A\d/) ? true : false
          break
        end
        break if pos > at + v.length
        pos = last
      end
      return true unless held
    end
    false
  end

  def self.cmd?(cmd, v)
    return false unless v =~ /[;&|`$<>\n(){}*?~#"']|\s-/
    return !(v =~ /\S\s*[;&|`$<>\n(]/).nil? if v.strip == cmd.strip
    places(cmd, v) do |at|
      q = nil
      i = 0
      while i < at
        c = cmd[i]
        if c == "\\" && q != "'"
          i += 1
        elsif q
          q = nil if c == q
        elsif c == "'" || c == '"'
          q = c
        end
        i += 1
      end
      next if (q == "'" && !v.include?("'")) || (q == '"' && v !~ /["`$\\]/)
      return true
    end
    false
  end

  def self.path?(p, v)
    (p.include?(v) && !(v =~ UP).nil?) || (!(v =~ DEEP).nil? && p.start_with?(v)) || (v.include?("\0") && p.include?(v))
  end

  def self.host?(host, v)
    host = host.delete("[]").downcase
    v = v.downcase
    return false unless host =~ INNER
    v == host || (URI.parse(v).hostname.to_s.downcase == host)
  rescue URI::Error
    false
  end

  # --- what happens then ---
  def self.check(kind, text)
    r = Thread.current[:revlock]
    return if r.nil? || Thread.current[:revlock_busy] || !text.is_a?(String) || text.length > 1_000_000
    found = false
    title = nil
    begin
      Thread.current[:revlock_busy] = true
      text = text.dup.force_encoding("UTF-8").scrub
      r[:values] ||= inputs(r[:env], r[:body])
      test = { sql: :sql?, cmd: :cmd?, path: :path?, ssrf: :host? }[kind]
      found = r[:values].any? { |v| send(test, text, v) }
      title = tell(kind, r[:env]) if found
    ensure
      Thread.current[:revlock_busy] = false
    end
    raise Stopped, title if found && MODE == "block"
  end

  def self.tell(kind, env)
    route = env["REQUEST_METHOD"].to_s + " " + (env["SCRIPT_NAME"].to_s + env["PATH_INFO"].to_s).split("/", -1).map { |s| s.empty? || s =~ /\A[A-Za-z_-]{1,30}\z/ ? s : "*" }.join("/")
    title = "#{MODE == 'block' ? 'Attack stopped' : 'Attack seen'}: #{NAMES[kind]}, #{route}"
    if Time.now.to_i - @told.fetch(title, 0) > 60
      @told.clear if @told.size > 500
      @told[title] = Time.now.to_i
      warn "[revlock] " + title
      frames = caller_locations(3, 40).reject { |l| l.path == __FILE__ }.reverse.map { |l| { filename: l.path.sub(Dir.pwd + "/", ""), lineno: l.lineno, function: l.label, in_app: !l.path.include?("/gems/") } }
      Thread.new { report(title, kind, route, frames) }
    end
    title
  end

  def self.report(title, kind, route, frames)
    d = URI.parse(ENV["REVLOCK_DSN"].to_s)
    return unless d.scheme == "https" || (d.scheme == "http" && %w[localhost 127.0.0.1].include?(d.host))
    body = JSON.generate(level: "error", platform: "ruby", release: ENV["REVLOCK_RELEASE"], environment: ENV["RACK_ENV"] || "production",
                         fingerprint: ["revlock-shield", kind.to_s, route], tags: { shield: kind.to_s },
                         exception: { values: [{ type: "Shield", value: title, stacktrace: { frames: frames } }] })
    http = Net::HTTP.new(d.host, d.port)
    http.use_ssl = d.scheme == "https"
    http.open_timeout = http.read_timeout = 5
    http.start { |h| h.post("/api#{d.path}/store/?sentry_key=#{URI.encode_www_form_component(d.user.to_s)}", body, "Content-Type" => "application/json") }
  rescue StandardError
    nil # no address, no report
  end

  # --- the places ---
  module Commands
    %i[system exec spawn `].each do |name|
      define_method(name) do |*args, &block|
        a = args.first.is_a?(Hash) ? args.drop(1) : args
        line = a.reject { |x| x.is_a?(Hash) }
        if line.size == 1
          RevlockShield.check(:cmd, line[0].to_s)
        elsif line.size > 2 && line[0].to_s =~ /(\A|\/)(ba|z|da|k)?sh\z/ && line[1].to_s =~ /\A-\w*c\z/
          RevlockShield.check(:cmd, line[2].to_s)
        end
        super(*args, &block)
      end
      private name
    end
  end

  module Files
    %i[open read binread readlines foreach write binwrite delete unlink new].each do |name|
      define_method(name) do |*args, **kw, &block|
        p = args.first
        p = p.to_path if p.respond_to?(:to_path)
        RevlockShield.check(:path, p) if p.is_a?(String)
        kw.empty? ? super(*args, &block) : super(*args, **kw, &block)
      end
    end
  end

  module Web
    def start(*args, &block)
      RevlockShield.check(:ssrf, address.to_s) unless started?
      super(*args, &block)
    end
  end

  # The first word of what is asked is the question itself in all of these.
  DRIVERS = {
    "SQLite3::Database" => %i[prepare execute_batch],
    "PG::Connection" => %i[exec exec_params async_exec async_exec_params query],
    "Mysql2::Client" => %i[query prepare]
  }.freeze
  @armed = {}

  def self.arm
    return if @armed.size == DRIVERS.size
    DRIVERS.each do |name, methods|
      next if @armed[name] || !Object.const_defined?(name)
      mod = Module.new do
        methods.each do |m|
          define_method(m) do |q, *args, &block|
            RevlockShield.check(:sql, q)
            super(q, *args, &block)
          end
        end
      end
      Object.const_get(name).prepend(mod)
      @armed[name] = true
    end
  end

  def self.start_once
    return if @started
    @started = true
    Object.prepend(Commands)
    Kernel.singleton_class.prepend(Module.new { Commands.instance_methods(false).each { |m| define_method(m, Commands.instance_method(m)) }; Commands.private_instance_methods(false).each { |m| define_method(m, Commands.instance_method(m)) } })
    File.singleton_class.prepend(Files)
    IO.singleton_class.prepend(Files)
    Net::HTTP.prepend(Web)
  end

  # --- the middleware ---
  def initialize(app)
    @app = app
    RevlockShield.start_once unless MODE == "off"
  end

  def call(env)
    return @app.call(env) if MODE == "off"
    RevlockShield.arm
    body = "".dup
    if (io = env["rack.input"])
      body = io.read(MAX).to_s
      if io.respond_to?(:rewind)
        io.rewind
      else
        require "stringio"
        env["rack.input"] = StringIO.new(body + io.read.to_s)
      end
    end
    before = Thread.current[:revlock]
    Thread.current[:revlock] = { env: env, body: body.force_encoding("UTF-8").scrub }
    begin
      @app.call(env)
    rescue Stopped => e
      [403, { "Content-Type" => "text/plain" }, [e.message]]
    ensure
      Thread.current[:revlock] = before
    end
  end
end

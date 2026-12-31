// The keeper owns Revlock's items in the login keychain. macOS ties an item to the exact program that made it, and every
// new version of Revlock is another program, so macOS would ask the person after each update. This one never changes: it
// is built and signed once, and the signed file is what every version carries. It hands a value over only to a program
// that macOS itself says is signed with Revlock's certificate, and it checks each message, not the process that sent it
// some time ago. Do not rebuild it: scripts/keeper.sh says what that would mean.
#include <Security/Security.h>
#include <mach/mach.h>
#include <string.h>
#include <unistd.h>

#define SERVICE "app.revlock.keeper"
#define REVLOCK CFSTR("identifier \"app.revlock\" and certificate leaf = H\"7413fb03dc5202529b53adc10645d76c8fe8e56e\"")

enum { READY = 1, GET, SET, DEL };
enum { REFUSED = 1, WRONG = 2 }; // OSStatus values are negative

typedef struct { uint32_t op; int32_t status; uint32_t quiet, n; char account[64]; char chain[512]; uint8_t data[256]; } Body;
typedef struct { mach_msg_header_t h; mach_msg_body_t b; mach_msg_port_descriptor_t p; Body x; } Msg;
typedef struct { Msg m; mach_msg_audit_trailer_t t; char room[64]; } In;

static int genuine(audit_token_t *t) {
  static audit_token_t good; static int have;
  if (have && !memcmp(&good, t, sizeof good)) return 1; // the token names one run of one program, so it is never reused
  int ok = 0;
  CFDataRef d = CFDataCreate(NULL, (const UInt8 *)t, sizeof *t);
  const void *k[] = {kSecGuestAttributeAudit}, *v[] = {d};
  CFDictionaryRef a = CFDictionaryCreate(NULL, k, v, 1, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
  SecCodeRef c = NULL; SecRequirementRef r = NULL;
  if (!SecCodeCopyGuestWithAttributes(NULL, a, kSecCSDefaultFlags, &c) && !SecRequirementCreateWithString(REVLOCK, kSecCSDefaultFlags, &r))
    ok = SecCodeCheckValidity(c, kSecCSStrictValidate, r) == errSecSuccess;
  if (c) CFRelease(c);
  if (r) CFRelease(r);
  CFRelease(a); CFRelease(d);
  if (ok) good = *t, have = 1;
  return ok;
}

static int put(mach_port_t to, mach_port_t give, Body *x) {
  Msg m; memset(&m, 0, sizeof m);
  m.h.msgh_bits = MACH_MSGH_BITS(MACH_MSG_TYPE_COPY_SEND, 0) | MACH_MSGH_BITS_COMPLEX;
  m.h.msgh_size = sizeof m; m.h.msgh_remote_port = to; m.b.msgh_descriptor_count = 1;
  m.p.name = give; m.p.disposition = give ? MACH_MSG_TYPE_MAKE_SEND : MACH_MSG_TYPE_COPY_SEND; m.p.type = MACH_MSG_PORT_DESCRIPTOR;
  m.x = *x;
  int e = mach_msg(&m.h, MACH_SEND_MSG | MACH_SEND_TIMEOUT, sizeof m, 0, 0, 3000, 0);
  memset_s(&m, sizeof m, 0, sizeof m);
  return e;
}

static int32_t work(Body *x) {
  if (memchr(x->account, 0, sizeof x->account) == NULL || memchr(x->chain, 0, sizeof x->chain) == NULL || x->n > sizeof x->data) return WRONG;
  SecKeychainSetUserInteractionAllowed(!x->quiet);
  SecKeychainRef chain = NULL; SecKeychainItemRef item = NULL;
  if (x->chain[0]) { OSStatus s = SecKeychainOpen(x->chain, &chain); if (s) return s; } // else the person's own
  UInt32 n = 0, al = (UInt32)strlen(x->account); void *p = NULL;
  OSStatus s = SecKeychainFindGenericPassword(chain, sizeof SERVICE - 1, SERVICE, al, x->account, x->op == GET ? &n : NULL, x->op == GET ? &p : NULL, &item);
  if (x->op == GET && !s) {
    if (n > sizeof x->data) s = WRONG; else memcpy(x->data, p, n), x->n = n;
    memset_s(p, n, 0, n); SecKeychainItemFreeContent(NULL, p);
  } else if (x->op == SET && s == errSecItemNotFound) {
    s = SecKeychainAddGenericPassword(chain, sizeof SERVICE - 1, SERVICE, al, x->account, x->n, x->data, NULL);
  } else if (x->op == SET && !s) {
    s = SecKeychainItemModifyAttributesAndData(item, NULL, x->n, x->data);
  } else if (x->op == DEL && !s) {
    s = SecKeychainItemDelete(item);
  }
  if (item) CFRelease(item);
  if (chain) CFRelease(chain);
  return s;
}

int main(void) {
  mach_port_t me, up; mach_port_array_t ps = NULL; mach_msg_type_number_t pn = 0;
  if (mach_ports_lookup(mach_task_self(), &ps, &pn) || pn < 1 || !ps[0]) return 3; // started by hand
  up = ps[0];
  if (mach_port_allocate(mach_task_self(), MACH_PORT_RIGHT_RECEIVE, &me)) return 4;
  Body hi; memset(&hi, 0, sizeof hi); hi.op = READY;
  if (put(up, me, &hi)) return 5;
  for (int idle = 0; idle < 30; idle++) {
    In m; memset(&m, 0, sizeof m);
    int e = mach_msg(&m.m.h, MACH_RCV_MSG | MACH_RCV_TIMEOUT | MACH_RCV_TRAILER_TYPE(MACH_MSG_TRAILER_FORMAT_0) | MACH_RCV_TRAILER_ELEMENTS(MACH_RCV_TRAILER_AUDIT), 0, sizeof m, me, 2000, 0);
    if (e == MACH_RCV_TIMED_OUT) { if (getppid() == 1) return 0; continue; }
    if (e) return 6;
    if (m.m.h.msgh_size != sizeof m.m || !(m.m.h.msgh_bits & MACH_MSGH_BITS_COMPLEX) || m.m.b.msgh_descriptor_count != 1 || m.m.p.type != MACH_MSG_PORT_DESCRIPTOR) { mach_msg_destroy(&m.m.h); continue; }
    Body *x = &m.m.x; mach_port_t to = m.m.p.name;
    if (!genuine(&m.t.msgh_audit)) { memset(x, 0, sizeof *x); x->status = REFUSED; }
    else x->status = work(x), idle = 0;
    put(to, MACH_PORT_NULL, x);
    memset_s(&m, sizeof m, 0, sizeof m);
    mach_port_deallocate(mach_task_self(), to);
  }
  return 0;
}

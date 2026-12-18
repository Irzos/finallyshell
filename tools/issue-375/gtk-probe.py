#!/usr/bin/env python3
"""GTK 3 wire probe. Run from the Finallyshell checkout. No display or compositor needed."""
import json, os, shutil, socket, struct, subprocess, tempfile
from pathlib import Path

# Mirror internal/linux/app.go's initialization, without linking MyGo.
SRC = r'''
#include <string.h>
#include <unistd.h>
#include <stdio.h>
extern const char *g_get_prgname(void);
extern void g_set_prgname(const char *);
extern int gtk_init_check(int *, char ***);
extern void *gtk_window_new(int);
extern void gtk_widget_show(void *);
extern void gdk_display_flush(void *);
extern void *gdk_display_get_default(void);
int main(int argc, char **argv) {
    char path[4096];
    ssize_t n = readlink("/proc/self/exe", path, sizeof(path)-1);
    if (n <= 0 || n >= sizeof(path)-1) return 1;
    path[n] = 0;
    if (argc == 2) g_set_prgname(argv[1]);
    if (!g_get_prgname()) g_set_prgname(strrchr(path, '/')+1);
    if (!gtk_init_check(NULL, NULL)) return 2;
    gtk_widget_show(gtk_window_new(0));
    gdk_display_flush(gdk_display_get_default());
    return 0;
}
'''

def word(i):
    return struct.pack('=I', i)

def string(s):
    b = s.encode()+b'\0'
    return word(len(b))+b+b'\0'*(-len(b)%4)

def receive(sock):
    # A private protocol stub: enumerate just enough globals for gtk_init_check.
    # Read the first real xdg_toplevel.set_app_id request, without drawing.
    def send(obj, op, data):
        sock.sendall(word(obj)+word(((8+len(data))<<16)|op)+data)
    interfaces = {1:'wl_display'}
    while True:
        header = sock.recv(8, socket.MSG_WAITALL)
        if not header:
            raise RuntimeError('no set_app_id')
        obj, op, size = struct.unpack('<IHH',header)
        data = sock.recv(size-8,socket.MSG_WAITALL) if size>8 else b''
        key = interfaces.get(obj),op
        first = int.from_bytes(data[:4],'little')
        if key == ('wl_display',1):
            interfaces[first]='wl_registry'
            for i,(name,v) in enumerate([('wl_compositor',4),('wl_shm',1),
                                           ('xdg_wm_base',1),('wl_output',2)],1):
                send(first,0,word(i)+string(name)+word(v))
        elif key == ('wl_display',0):
            send(first,0,word(1))
            send(1,1,word(first))
            interfaces.pop(first,None)
        elif key == ('wl_registry',0):
            name = data[8:].split(b'\0')[0].decode()
            bound = int.from_bytes(data[-4:],'little')
            interfaces[bound]=name
            if name=='wl_shm':
                send(bound,0,word(0))
                send(bound,0,word(1))
            if name=='wl_output':
                send(bound,0,struct.pack('=5i',0,0,300,200,0)+string('test')+string('test')+word(0))
                send(bound,1,struct.pack('=4i',3,1280,800,60000))
                send(bound,2,b'')
        elif key==('xdg_wm_base',2):
            interfaces[first]='xdg_surface'
        elif key==('xdg_surface',1):
            interfaces[first]='xdg_toplevel'
        elif key==('xdg_toplevel',3):
            return data[4:4+first-1].decode()

def probe(path, args):
    server,client = socket.socketpair()
    server.settimeout(5)
    env = dict(os.environ, WAYLAND_SOCKET=str(client.fileno()), WAYLAND_DISPLAY='probe',
               XDG_RUNTIME_DIR=str(path.parent), GDK_BACKEND='wayland', GTK_MODULES='',
               NO_AT_BRIDGE='1', GSETTINGS_BACKEND='memory', WAYLAND_DEBUG='client')
    with server,client,subprocess.Popen([path,*args], env=env,pass_fds=(client.fileno(),),
                                        stderr=subprocess.PIPE) as child:
        client.close()
        try:
            result=receive(server)
            log=child.communicate(timeout=5)[1].decode()
            if child.returncode:
                raise RuntimeError(log)
            print(path.name, *(args or ['(default)']), '=>',result)
            return result
        except Exception:
            child.kill()
            print(child.communicate()[1].decode())
            raise

config=json.loads(Path('mygo.json').read_text())
assert config['name']=='Finallyshell' and not config.get('slug')
with tempfile.TemporaryDirectory() as tmp:
    exe=Path(tmp)/'finallyshell'
    subprocess.run(['cc','-x','c','-','-o',exe,'-l:libgtk-3.so.0','-l:libgdk-3.so.0',
                    '-l:libglib-2.0.so.0'],input=SRC,text=True,check=True)
    alias=Path(tmp)/'alias'
    alias.symlink_to(exe)
    renamed=exe.with_name('FinallyShell')
    shutil.copy2(exe,renamed)
    for path,args,expect in [(exe,[],'finallyshell'),(alias,[],'finallyshell'),
                             (renamed,[],renamed.name),(exe,[config['identifier']],config['identifier'])]:
        actual=probe(path,args)
        if actual!=expect:
            raise RuntimeError((actual,expect))

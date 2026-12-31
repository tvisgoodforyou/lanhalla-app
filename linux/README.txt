LANHALLA FOR LINUX (Nederlands: LEESMIJ.txt)

There is nothing to install, but there are two downloads:
- lanhalla-linux.tar.gz for a PC with a 64-bit Intel or AMD processor.
- lanhalla-raspberry-pi.tar.gz for every Raspberry Pi.

1. Unpack the download first, for example with:
     tar -xzf lanhalla-linux.tar.gz
   Use the name of the file that you downloaded.
2. Open a terminal in the folder lanhalla and type:
     ./lanhalla
   Do not use sudo: Lanhalla does not need it. Your browser opens by itself.
3. Is there a firewall on this PC? Then open port 8420 for your own network.
   Without it, phones cannot connect. See below.
4. Keep the terminal open during the LAN party.
5. Done? In the management page, open Settings and click "Stop Lanhalla", or
   press Ctrl+C in the terminal. Closing only the browser does not stop
   Lanhalla.

Everything in pictures? Open index.html in the folder in-pictures.

Free for noncommercial use. The licence is in LICENCES.txt.

Can a phone not connect?
The phone must be on the same Wi-Fi as this PC, not a guest network. If that
is right, it is often the firewall. Use the lines for your system. UDP 8432 is
only for the game view of players.
- Ubuntu, Mint and others with ufw. Does your address not start with 192.168?
  Then use 10.0.0.0/8 or 172.16.0.0/12 instead.
     sudo ufw allow from 192.168.0.0/16 to any port 8420 proto tcp
     sudo ufw allow from 192.168.0.0/16 to any port 8432 proto udp
- Fedora, openSUSE and others with firewalld. This lasts until a restart.
     sudo firewall-cmd --add-port=8420/tcp
     sudo firewall-cmd --add-port=8432/udp
Never open these ports in your router.

This PC must also be awake. While Lanhalla runs, the PC does not go to sleep by
itself on GNOME, KDE Plasma, Xfce and systems without a desktop that use
systemd. The screen may go off and you can lock the PC. But it still sleeps when
you close the lid or choose Suspend. On another desktop, turn automatic suspend
off yourself.

Another Lanhalla is running on this network?
Only one Lanhalla can run per network. A second one says where the first one
runs and does not start. Stop the first one, or join that one. Is it not yours,
or is the message wrong? Type ANYWAY in that window and press Enter.
Lanhalla looks only when it starts, and only on port 8420 or the port you chose.
It does not see a PC on a guest network or behind a firewall that also keeps
phones out.

Raspberry Pi
Every model works, with a 32-bit or a 64-bit system: ./lanhalla picks the
right program by itself. Some things are too much for the older models. When
you open the management page the first time, Lanhalla shows which model you
have and what is too much, and turns that off if you agree:
- Pi 1, Zero and Zero W: the game view of players, and the album.
- Pi 2, Pi 3 and Zero 2 W: the game view of players.
- Pi 4, Pi 5, 400, 500 and newer: nothing.
You can turn it on again later, under "Stream and screen" or in Settings.
- Try the game view before the LAN party, also on a Pi 4 or 5.
- Is the browser slow on the Pi itself? Manage it from another PC, as below.
- A cable to the router works better than Wi-Fi.
- Use a USB stick for the backups, in Settings: a memory card can wear out.

A server without a screen
The main organiser can only manage Lanhalla on this PC itself. From another PC
you can do that through ssh. Type this there, with your own name and address,
and then open http://localhost:8420/beheer in the browser there:
     ssh -L 8420:localhost:8420 name@192.168.1.10
To keep Lanhalla running after you close the terminal, start it with:
     nohup ./lanhalla -no-browser > lanhalla.log 2>&1 &

Your data
Everything is in the folder .config/Lanhalla in your home folder, with the
backups in it. To update, stop Lanhalla and unpack the new version. Your data
stays.

Forgot the password? Stop Lanhalla and type:
     ./lanhalla -reset-password


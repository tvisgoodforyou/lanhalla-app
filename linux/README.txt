LANHALLA FOR LINUX (Nederlands: LEESMIJ.txt)

There is nothing to install, but there are two downloads:
- lanhalla-linux.tar.gz for a PC with a 64-bit Intel or AMD processor.
- lanhalla-raspberry-pi.tar.gz for a Raspberry Pi. See below which ones.
Does it say "Exec format error"? Then you have the other one.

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

Raspberry Pi
Lanhalla needs a 64-bit system. To check yours, type:
     uname -m
- aarch64: this works.
- armv6l or armv7l: this does not work. On a Pi 3, 4, 5, 400, 500 or Zero 2 W
  you can put the 64-bit version of Raspberry Pi OS on the card. The first Pi,
  the Zero and the Zero W cannot run it, and neither can most Pi 2 models.
Which model do you have? Type:
     tr -d '\0' < /proc/device-tree/model; echo
The game view of players and broadcasting ask much more of a Pi than the rest.
Try them before the LAN party. A cable to the router helps. Use a USB stick
for the backups, in Settings: a memory card can wear out.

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


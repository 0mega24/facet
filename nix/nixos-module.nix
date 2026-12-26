# The user at the screen may open an Elgato device.
{ pkgs, ... }:
{
  services.udev.packages = [
    # Not extraRules: uaccess works only in a file before 73-seat-late.rules.
    (pkgs.writeTextDir "lib/udev/rules.d/70-facet.rules" ''
      KERNEL=="hidraw*", SUBSYSTEM=="hidraw", KERNELS=="*:0FD9:*", TAG+="uaccess"
    '')
  ];
}

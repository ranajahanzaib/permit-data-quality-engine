import type { Metadata } from "next";
import "./styles.css";
export const metadata: Metadata = {
  title: "PermitSignal — Trust every record",
  description: "Municipal permit data reliability workbench",
};
export default function RootLayout({
  children,
}: Readonly<{ children: React.ReactNode }>) {
  return (
    <html lang="en">
      <body>{children}</body>
    </html>
  );
}

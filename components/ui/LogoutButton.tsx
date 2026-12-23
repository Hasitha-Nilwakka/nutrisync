"use client"
import axios from "axios";
import { LogOut } from "lucide-react";
import { Button } from "./button";
import { useRouter } from "next/navigation";

// LogoutButton clears the session and returns the user to the landing page.
// It renders an icon-only trigger on small screens and shows the "Logout" label from sm up.
export default function LogoutButton() {
    const router = useRouter()
    const handleLogout = async() => {
        try {
            await axios.post(
                '/api/auth/logout'
            )

            router.replace('/')
            router.refresh()
        } catch {
            console.error('something went wrong')
        }
    }
    return (
        <Button
            variant={'outline'}
            aria-label="Log out"
            title="Log out"
            onClick={ () => handleLogout()}
        >
            <LogOut className="size-4 sm:hidden" aria-hidden="true" />
            <span className="hidden sm:inline">Logout</span>
        </Button>
    )
}
